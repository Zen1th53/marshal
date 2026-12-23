package webboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// The provider's own functions in the conversation on the page. What is known
// about them is in the frame (ConversationFacts); these two paths carry out what
// the owner picks. A pick counts for this conversation only.
const (
	providerPath = "/api/conversation/provider"
	picturePath  = "/api/conversation/picture"
)

// maxMessagePictures is what the host takes with one message.
const maxMessagePictures = 8

// ProviderControl reaches the host with the owner's authority, so the server
// asks for the page's own session first.
type ProviderControl struct {
	// Do carries out one operation. The same request ID has one effect.
	Do func(ctx context.Context, conversation, request string, op control.SessionOperation) (control.SessionReply, error)
	// Send gives a message to the host, with pictures or longer than SayMax,
	// once for each request.
	Send func(ctx context.Context, conversation, request, text string, pictures []control.Ref) error
	// Switch makes another engine the Marshal and chooses one of its models. The
	// same request ID has one effect and can be asked about again, also when the
	// Board shows the new engine's conversation by then; shown says whether it
	// still shows the one that was asked from. handled is false for a new request
	// that is not a change of the engine.
	Switch func(ctx context.Context, conversation, request, provider, model string, shown bool) (reply ProviderReply, handled bool, err error)
	// Here is what Marshal itself knows and the provider does not say.
	Here func(ctx context.Context) ProviderPlace
}

// ProviderPlace is the folder the agent works in and Marshal's own commands. An
// empty branch is not known.
type ProviderPlace struct {
	Folder string `json:"folder"`
	Branch string `json:"branch"`
	// Commands are those that the Web Board runs.
	Commands []MarshalCommand `json:"commands"`
	// Names are all of Marshal's command names, without the slash. The bare
	// name of one of them never means a command of the provider.
	Names []string `json:"names"`
}

// MarshalCommand is a line that starts a command of Marshal.
type MarshalCommand struct {
	Line    string `json:"line"`
	Hint    string `json:"hint"` // its arguments
	Meaning string `json:"meaning"`
	Manual  bool   `json:"manual,omitempty"` // only in Manual work mode
}

// ConfigureProvider enables the pickers, the provider's commands and pictures.
func (s *Server) ConfigureProvider(c ProviderControl) { s.provider.Store(&c) }

type providerRequest struct {
	Conversation string        `json:"conversation"`
	Action       string        `json:"action"`
	Request      string        `json:"request"`
	Value        control.Ref   `json:"value"`
	Text         string        `json:"text"`
	Turn         control.Ref   `json:"turn"`
	Pictures     []control.Ref `json:"pictures"`
	// Provider is the engine of a chosen model, empty for the one that answers.
	Provider string `json:"provider"`
}

// ProviderReply answers both paths. Status is done, pending (ask again with the
// same request) or refused.
type ProviderReply struct {
	Status string `json:"status"`
	Text   string `json:"text"`
	// Current is the value in use after a pick, which may be another one.
	Current string `json:"current,omitempty"`
	// Files is the answer to a search, also when it is empty.
	Files   []string       `json:"files,omitempty"`
	More    bool           `json:"more,omitempty"`
	Place   *ProviderPlace `json:"place,omitempty"`
	Picture string         `json:"picture,omitempty"`
}

// serveProvider serves both paths. The caller has checked the session.
func (s *Server) serveProvider(w http.ResponseWriter, q *http.Request) {
	if site := q.Header.Get("Sec-Fetch-Site"); !s.originAllowed(q.Header.Get("Origin")) || site != "" && site != "same-origin" {
		refuse(w, http.StatusForbidden, "The conversation is changed only from the Board's own page.")
		return
	}
	kind, _, err := mime.ParseMediaType(q.Header.Get("Content-Type"))
	picture := q.URL.Path == picturePath
	if err != nil || picture != strings.HasPrefix(kind, "image/") || !picture && kind != "application/json" {
		refuse(w, http.StatusUnsupportedMediaType, "This is not something a message can take.")
		return
	}
	var req providerRequest
	var put control.PutAttachment
	if picture {
		if s.sink == nil {
			refuse(w, http.StatusForbidden, "This Board is read-only.")
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, q.Body, control.MaxAttachmentBytes))
		if err != nil {
			var large *http.MaxBytesError
			if errors.As(err, &large) {
				refuse(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("A picture has at most %d MiB.", control.MaxAttachmentBytes>>20))
				return
			}
			refuse(w, http.StatusBadRequest, "The picture did not arrive whole.")
			return
		}
		req = providerRequest{Conversation: q.URL.Query().Get("conversation"), Request: q.URL.Query().Get("request")}
		// The host reads the real type from the picture. The owner's name for
		// the file stays in the browser.
		put = control.PutAttachment{FileName: "picture", MediaType: kind, Data: data}
	} else if !decodeStrict(w, q, conversationBody, &req) {
		return
	}
	host := s.provider.Load()
	if host == nil {
		refuse(w, http.StatusServiceUnavailable, "This Board has no conversation of a Marshal host.")
		return
	}
	src, ok := s.conversationShown()
	shown := ok && req.Conversation != "" && src.Conversation == req.Conversation
	// A change of the engine ends this conversation, so the page may still ask
	// about it when the Board shows the next one.
	engine := req.Provider != "" && req.Action == "model" && host.Switch != nil
	if req.Provider != "" && (!engine || !control.Ref(req.Provider).Valid() || !req.Value.Valid() || !control.Ref(req.Request).Valid()) {
		refuse(w, http.StatusBadRequest, "Only a model can be chosen for another engine.")
		return
	}
	const other = "The Board shows another conversation now."
	if !shown && (!engine || req.Conversation == "") {
		refuse(w, http.StatusConflict, other)
		return
	}
	if s.sink == nil && req.Action != "here" {
		refuse(w, http.StatusForbidden, "This Board is read-only.")
		return
	}
	type outcome struct {
		reply ProviderReply
		err   error
	}
	pending := ProviderReply{Status: "pending", Text: "Not finished yet."}
	// The provider may take its time. The page then asks again.
	done := make(chan outcome, 1)
	ctx, cancel := context.WithTimeout(q.Context(), conversationWait)
	defer cancel()
	go func() {
		var out outcome
		if picture {
			out.reply, out.err = putPicture(ctx, host, src, req.Request, put)
		} else {
			handled := false
			if engine {
				out.reply, handled, out.err = host.Switch(ctx, req.Conversation, req.Request, req.Provider, string(req.Value), shown)
			}
			if !handled && !shown {
				out.err = fmt.Errorf("%w: %s", model.ErrConflict, other)
			} else if !handled {
				out.reply, out.err = providerAction(ctx, host, src, req)
			}
		}
		done <- out
	}()
	var out outcome
	select {
	case out = <-done:
	case <-ctx.Done():
		out.reply = pending
	}
	if !s.allowRead(w, q) {
		return
	}
	switch {
	case out.err == nil:
		writeJSON(w, http.StatusOK, out.reply)
	case !ConversationRefused(out.err):
		// The answer was lost, not the action.
		writeJSON(w, http.StatusOK, pending)
	default:
		refuse(w, http.StatusConflict, conversationMask(src, ConversationRefusal(out.err)))
	}
}

func putPicture(ctx context.Context, host *ProviderControl, src ThreadSource, request string, put control.PutAttachment) (ProviderReply, error) {
	reply, err := host.Do(ctx, src.Conversation, request, put)
	if err != nil {
		return ProviderReply{}, err
	}
	if reply.Attachment == nil {
		return ProviderReply{Status: "pending", Text: "Not finished yet."}, nil
	}
	return ProviderReply{Status: "done", Picture: string(reply.Attachment.ID)}, nil
}

func providerAction(ctx context.Context, host *ProviderControl, src ThreadSource, req providerRequest) (ProviderReply, error) {
	var op control.SessionOperation
	done := ProviderReply{Status: "done"}
	current := func(*control.SessionFacts) control.Choices { return control.Choices{} }
	switch req.Action {
	case "here":
		place := host.Here(ctx)
		place.Folder, place.Branch = conversationMask(src, filepath.Base(place.Folder)), conversationMask(src, place.Branch)
		done.Place = &place
		return done, nil
	case "files":
		reply, err := host.Do(ctx, src.Conversation, "", control.FindFiles{Query: req.Text, Limit: 50})
		if err != nil || reply.Files == nil {
			return ProviderReply{}, errors.Join(err, model.ErrUnavailable)
		}
		done.More = reply.Files.More
		for _, file := range reply.Files.Files {
			// A name with something hidden in it could not be given back.
			if name := string(file); conversationMask(src, name) == name {
				done.Files = append(done.Files, name)
			}
		}
		return done, nil
	case "send":
		if len(req.Pictures) > maxMessagePictures || slices.ContainsFunc(req.Pictures, func(id control.Ref) bool { return !id.Valid() || strings.Contains(string(id), ",") }) {
			return ProviderReply{}, fmt.Errorf("%w: a message takes at most %d pictures", model.ErrInvalid, maxMessagePictures)
		}
		if len(req.Text) > control.MaxSessionText {
			return ProviderReply{}, fmt.Errorf("%w: a message has at most %d KiB", model.ErrInvalid, control.MaxSessionText>>10)
		}
		if len(req.Pictures) == 0 && strings.HasPrefix(strings.TrimSpace(req.Text), "/") {
			return ProviderReply{}, fmt.Errorf("%w: a command does not go this way", model.ErrInvalid)
		}
		if !control.Ref(req.Request).Valid() || strings.TrimSpace(req.Text) == "" {
			return ProviderReply{}, fmt.Errorf("%w: a message needs some words", model.ErrInvalid)
		}
		done.Text = "Sent to the Marshal."
		return done, host.Send(ctx, src.Conversation, req.Request, strings.TrimSpace(req.Text), req.Pictures)
	case "model":
		op, current = control.ChooseModel{Model: req.Value}, func(f *control.SessionFacts) control.Choices { return f.Model }
	case "level":
		op, current = control.ChooseLevel{Level: req.Value}, func(f *control.SessionFacts) control.Choices { return f.Level }
	case "mode":
		op, current = control.ChooseMode{Mode: req.Value}, func(f *control.SessionFacts) control.Choices { return f.Mode }
	case "command":
		op, done.Text = control.RunProviderCommand{Command: req.Value, Arguments: strings.TrimSpace(req.Text)}, "Sent as a command."
	case "stop":
		op, done.Text = control.StopTurn{Turn: req.Turn}, "The reply was stopped."
	case "add":
		op, done.Text = control.AddToTurn{Turn: req.Turn, Message: control.Ref(req.Request), Text: strings.TrimSpace(req.Text)}, "Added to the running turn."
	default:
		return ProviderReply{}, model.ErrInvalid
	}
	reply, err := host.Do(ctx, src.Conversation, req.Request, op)
	if err != nil {
		return ProviderReply{}, err
	}
	if reply.State == control.Accepted {
		return ProviderReply{Status: "pending", Text: "Not finished yet."}, nil
	}
	if reply.Facts != nil {
		done.Current = string(current(reply.Facts).Current)
	}
	if reply.Message != nil {
		switch reply.Message.State {
		case "uncertain":
			done.Text = "It is not known whether this arrived. The conversation asks you about it."
		case "refused":
			return ProviderReply{}, fmt.Errorf("%w: the provider refused it", model.ErrConflict)
		case "intent":
			done.Text = "It waits for its turn."
		}
	}
	return done, nil
}
