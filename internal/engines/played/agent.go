package played

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/engines/played/script"
	"github.com/Zen1th53/marshal/internal/engines/played/tools"
)

type object = map[string]any

const (
	invalidParams  = -32602
	methodNotFound = -32601
	failed         = -32603
	limitReached   = -32003
	unknown        = -32002
)

// Agent plays one conversation. For the session it is the process of an adapter.
type Agent struct {
	stage  *Stage
	script *script.Script
	env    []string

	in, out   *io.PipeReader // what Marshal writes, and what it reads
	toIt, say *io.PipeWriter
	life      context.Context
	end       context.CancelFunc
	works     sync.WaitGroup
	stop      sync.Once
	stopErr   error
	writing   sync.Mutex

	// Set before the first turn, and then only read.
	id, folder string
	awake      bool // the time that the start takes is over
	servers    []server
	held       bool                     // it asks before every change of a file, whatever the script says
	clients    map[string]*tools.Client // only the running turn uses it, and Stop after it

	mu                  sync.Mutex
	model, effort, mode string
	answers             map[string]chan json.RawMessage // by the ID of a request to Marshal
	asked               int
	cancel              context.CancelFunc // of the running turn
}

type server struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"env"`
}

// Begin starts an agent that plays a script. env is what its tool servers get.
func (s *Stage) Begin(p *Play, folder string, env []string) *Agent {
	a := &Agent{stage: s, script: p.script, env: env, folder: folder, clients: map[string]*tools.Client{}, answers: map[string]chan json.RawMessage{}}
	a.in, a.toIt = io.Pipe()
	a.out, a.say = io.Pipe()
	a.life, a.end = context.WithCancel(context.Background())
	a.take(p.script.Models[0])
	if len(p.script.Modes) > 0 {
		a.mode = p.script.Modes[0].ID
	}
	a.works.Go(a.serve)
	return a
}

// Input is where Marshal writes to the agent.
func (a *Agent) Input() io.WriteCloser { return a.toIt }

// Output is where Marshal reads what the agent says.
func (a *Agent) Output() io.ReadCloser { return a.out }

// Stop ends the agent and its tool servers. Every call waits for the same stop.
func (a *Agent) Stop() error {
	a.stop.Do(func() {
		a.end()
		_ = a.toIt.Close()
		_ = a.say.Close()
		a.works.Wait() // so nothing opens a tool server any more
		for _, c := range a.clients {
			a.stopErr = errors.Join(a.stopErr, c.Close())
		}
	})
	return a.stopErr
}

// take makes a model the one of the conversation, with its usual level.
func (a *Agent) take(m script.Model) { a.model, a.effort = m.ID, m.Usual }

func (a *Agent) write(message object) {
	message["jsonrpc"] = "2.0"
	line, _ := json.Marshal(message)
	a.writing.Lock()
	defer a.writing.Unlock()
	_, _ = a.say.Write(append(line, '\n')) // it fails only when nobody listens any more
}

func (a *Agent) update(kind string, fields object) {
	fields["sessionUpdate"] = kind
	a.write(object{"method": "session/update", "params": object{"sessionId": a.id, "update": fields}})
}

// ask asks Marshal something and waits for the answer or the end of ctx.
func (a *Agent) ask(ctx context.Context, method string, params object) (json.RawMessage, error) {
	got := make(chan json.RawMessage, 1)
	a.mu.Lock()
	a.asked++
	id := "ask-" + strconv.Itoa(a.asked)
	a.answers[id] = got
	a.mu.Unlock()
	params["sessionId"] = a.id
	a.write(object{"id": id, "method": method, "params": params})
	select {
	case answer := <-got:
		return answer, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Params struct {
		Folder  string   `json:"cwd"`
		ID      string   `json:"sessionId"`
		Servers []server `json:"mcpServers"`
		Option  string   `json:"configId"`
		Value   string   `json:"value"`
		Prompt  []struct {
			Text string `json:"text"`
		} `json:"prompt"`
		Meta struct {
			Played struct {
				Asks bool `json:"asksBeforeChanges"`
			} `json:"played"`
		} `json:"_meta"`
	} `json:"params"`
}

// serve reads what Marshal writes, to its end.
func (a *Agent) serve() {
	defer a.say.Close()
	lines := bufio.NewReader(a.in)
	for {
		line, err := lines.ReadBytes('\n')
		var r request
		if json.Unmarshal(line, &r) == nil {
			a.handle(r)
		}
		if err != nil {
			return
		}
	}
}

// pause lets the time pass that the script says, or ends with the agent.
func (a *Agent) pause(d time.Duration) {
	if a.stage.Faster > 0 {
		d /= time.Duration(a.stage.Faster)
	}
	if d <= 0 {
		return
	}
	select {
	case <-time.After(d):
	case <-a.life.Done():
	}
}

// ours is how the ID of every conversation of the played engine begins.
const ours = "played-"

func (a *Agent) handle(r request) {
	if !a.awake {
		a.awake = true
		a.pause(a.script.Starts)
	}
	reply := func(result any) { a.write(object{"id": r.ID, "result": result}) }
	refuse := func(code int, why string) {
		a.write(object{"id": r.ID, "error": object{"code": code, "message": why}})
	}
	switch r.Method {
	case "": // an answer to ask
		var id string
		_ = json.Unmarshal(r.ID, &id)
		a.mu.Lock()
		got := a.answers[id]
		delete(a.answers, id)
		a.mu.Unlock()
		if got != nil {
			got <- r.Result
		}
	case "initialize":
		sessions := object{"close": object{}}
		if a.script.Remembers {
			sessions["resume"] = object{}
		}
		reply(object{"protocolVersion": 1, "agentInfo": object{"name": "played", "title": "Played", "version": "1"}, "authMethods": []object{},
			"agentCapabilities": object{"auth": object{"status": object{}}, "quota": object{}, "promptCapabilities": object{"image": true, "embeddedContext": true},
				"sessionCapabilities": sessions}})
		a.write(object{"method": "auth/status_update", "params": signedIn})
	case "auth/status":
		reply(signedIn)
	case "quota/status":
		reply(a.quota())
	case "session/new", "session/resume":
		a.id, a.servers, a.held = ours+signs(8), r.Params.Servers, r.Params.Meta.Played.Asks
		if r.Method == "session/resume" {
			if !a.script.Remembers || !strings.HasPrefix(r.Params.ID, ours) {
				refuse(unknown, "there is no such conversation")
				return
			}
			a.id = r.Params.ID
		}
		if r.Params.Folder != "" {
			a.folder = r.Params.Folder
		}
		a.mu.Lock()
		options := a.options()
		a.mu.Unlock()
		reply(object{"sessionId": a.id, "configOptions": options})
		a.room(a.script.Context)
	case "session/set_config_option":
		a.pause(a.script.Changes)
		a.mu.Lock()
		ok := a.choose(r.Params.Option, r.Params.Value)
		options := a.options()
		a.mu.Unlock()
		if !ok {
			refuse(invalidParams, "there is no such option")
			return
		}
		reply(object{"configOptions": options})
	case "session/prompt":
		var texts []string
		for _, part := range r.Params.Prompt {
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		}
		ctx, cancel := context.WithCancel(a.life)
		a.mu.Lock()
		a.cancel = cancel
		a.mu.Unlock()
		a.works.Go(func() {
			defer cancel()
			result, refusal := a.play(ctx, strings.Join(texts, "\n\n"))
			if refusal != nil {
				a.write(object{"id": r.ID, "error": refusal})
				return
			}
			reply(result)
		})
	case "session/cancel":
		a.mu.Lock()
		if a.cancel != nil {
			a.cancel()
		}
		a.mu.Unlock()
	case "session/close":
		reply(object{})
	default:
		if len(r.ID) > 0 {
			refuse(methodNotFound, "there is no such method")
		}
	}
}

var signedIn = object{"state": "not_required"}

// signs are n signs that differ each time.
func signs(n int) string {
	raw := make([]byte, n/2)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func (a *Agent) room(r script.Room) {
	if r.Size > 0 {
		a.update("usage_update", object{"used": r.Used, "size": r.Size})
	}
}

// modelNow is the model that is set. Agent.mu is held.
func (a *Agent) modelNow() script.Model {
	return a.script.Models[slices.IndexFunc(a.script.Models, func(m script.Model) bool { return m.ID == a.model })]
}

// choose sets an option. Agent.mu is held.
func (a *Agent) choose(option, value string) bool {
	switch option {
	case "model":
		for _, m := range a.script.Models {
			if m.ID == value {
				a.take(m)
				return true
			}
		}
	case "effort":
		if slices.Contains(a.modelNow().Levels, value) {
			a.effort = value
			return true
		}
	case "mode":
		if slices.ContainsFunc(a.script.Modes, func(m script.Mode) bool { return m.ID == value }) {
			a.mode = value
			return true
		}
	}
	return false
}

// options are those of the conversation as they are now. Agent.mu is held.
func (a *Agent) options() []object {
	option := func(id, category, now string, values []object) object {
		return object{"id": id, "category": category, "type": "select", "currentValue": now, "options": values}
	}
	var models, levels, modes []object
	for _, m := range a.script.Models {
		models = append(models, object{"value": m.ID, "name": m.Name, "description": m.About})
	}
	all := []object{option("model", "model", a.model, models)}
	for _, level := range a.modelNow().Levels {
		first, size := utf8.DecodeRuneInString(level)
		levels = append(levels, object{"value": level, "name": string(unicode.ToUpper(first)) + level[size:]})
	}
	if len(levels) > 0 {
		all = append(all, option("effort", "thought_level", a.effort, levels))
	}
	for _, m := range a.script.Modes {
		modes = append(modes, object{"value": m.ID, "name": m.Name, "description": m.About})
	}
	if len(modes) > 0 {
		all = append(all, option("mode", "mode", a.mode, modes))
	}
	return all
}

// asks says what the mode asks about. Without modes it asks about everything.
func (a *Agent) asks() (commands, rest bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, m := range a.script.Modes {
		if m.ID == a.mode {
			return m.Commands, m.Rest
		}
	}
	return true, true
}

// reads reports a mode in which nothing is written without a yes.
func (a *Agent) reads() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(a.script.Modes, func(m script.Mode) bool { return m.ID == a.mode && m.Reads })
}

// quota are the allowances of the script. While a limit is reached the first is used up.
func (a *Agent) quota() object {
	var meters []object
	now := time.Now()
	for i, w := range a.script.Allowances {
		used, back := w.Used, now.Add(w.Back)
		if until := a.stage.fullUntil(); i == 0 && until.After(now) {
			used, back = 100, until
		}
		meters = append(meters, object{"meterId": strconv.Itoa(i), "label": w.Name, "usedPercent": used, "window": w.Window, "resetsAt": back.Format(time.RFC3339)})
	}
	return object{"pools": []object{{"poolId": "plan", "label": "Plan", "meters": meters}}}
}
