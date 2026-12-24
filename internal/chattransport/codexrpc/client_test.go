//go:build governed

package codexrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// patience is only reached by a test that fails.
const patience = 10 * time.Second

// fakeServer is the other end of a client: the test scripts every line.
type fakeServer struct {
	t   *testing.T
	in  *os.File
	out *os.File
	got *bufio.Reader
}

func connect(t *testing.T, l limits, handled ...string) (*Client, *fakeServer) {
	t.Helper()
	serverIn, stdin, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, serverOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(stdin, stdout, l, handled)
	t.Cleanup(func() {
		c.Close()
		_ = serverIn.Close()
		_ = serverOut.Close()
	})
	return c, &fakeServer{t: t, in: serverIn, out: serverOut, got: bufio.NewReader(serverIn)}
}

func (s *fakeServer) say(lines ...string) {
	s.t.Helper()
	if _, err := io.WriteString(s.out, strings.Join(lines, "\n")+"\n"); err != nil {
		s.t.Error(err)
	}
}

// hear returns the next line the client sent.
func (s *fakeServer) hear() string {
	s.t.Helper()
	_ = s.in.SetReadDeadline(time.Now().Add(patience))
	line, err := s.got.ReadString('\n')
	if err != nil {
		s.t.Errorf("the server heard nothing: %v", err)
	}
	return strings.TrimSuffix(line, "\n")
}

func (s *fakeServer) expect(want string) {
	s.t.Helper()
	if got := s.hear(); got != want {
		s.t.Errorf("the server heard\n %s\nwant\n %s", got, want)
	}
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	t.Cleanup(cancel)
	return ctx
}

type outcome struct {
	result string
	err    error
}

func ask(ctx context.Context, c *Client, method string, params any) <-chan outcome {
	done := make(chan outcome, 1)
	go func() {
		result, err := c.Request(ctx, method, params)
		done <- outcome{string(result), err}
	}()
	return done
}

func next(t *testing.T, c *Client) Message {
	t.Helper()
	m, err := c.Next(background(t))
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	return m
}

func wantLost(t *testing.T, err, cause error) {
	t.Helper()
	if !errors.Is(err, ErrLost) || !errors.Is(err, cause) {
		t.Fatalf("got %v, want a lost connection because of %v", err, cause)
	}
}

func waitLost(t *testing.T, c *Client) {
	t.Helper()
	select {
	case <-c.Lost():
	case <-time.After(patience):
		t.Fatal("the connection did not end")
	}
}

func TestRequestsAndNotificationsOnTheWire(t *testing.T) {
	c, s := connect(t, defaultLimits)
	first := ask(background(t), c, "initialize", map[string]any{"clientInfo": map[string]string{"name": "x"}})
	s.expect(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"x"}}}`)
	s.say(`{"id":1,"result":{"userAgent":"synthetic"}}`)
	if got := <-first; got.err != nil || got.result != `{"userAgent":"synthetic"}` {
		t.Fatalf("got %+v", got)
	}
	if err := c.Notify(background(t), "initialized", nil); err != nil {
		t.Fatal(err)
	}
	s.expect(`{"method":"initialized"}`)

	second := ask(background(t), c, "a", map[string]string{"text": "two\nlines"})
	s.expect(`{"id":2,"method":"a","params":{"text":"two\nlines"}}`)
	third := ask(background(t), c, "b", nil)
	s.expect(`{"id":3,"method":"b"}`)
	// Replies may come in any order, and null is a result.
	s.say(`{"id":3,"result":null}`, ``, `{"id":2,"result":2,"error":null}`)
	if got := <-second; got.err != nil || got.result != "2" {
		t.Fatalf("got %+v", got)
	}
	if got := <-third; got.err != nil || got.result != "null" {
		t.Fatalf("got %+v", got)
	}
}

func TestServerErrorIsTypedAndNotALostMessage(t *testing.T) {
	c, s := connect(t, defaultLimits)
	done := ask(background(t), c, "turn/start", nil)
	s.hear()
	s.say(`{"id":1,"error":{"code":-32600,"message":"no such thread","data":{"k":1}}}`)
	got := <-done
	var refused *Error
	if !errors.As(got.err, &refused) || refused.Code != -32600 || string(refused.Data) != `{"k":1}` {
		t.Fatalf("got %v", got.err)
	}
	if errors.Is(got.err, ErrNotSent) || errors.Is(got.err, ErrLost) || c.Err() != nil {
		t.Fatalf("a refusal must keep the connection: %v, %v", got.err, c.Err())
	}
}

func TestEventsBeforeTheReplyKeepTheirOrder(t *testing.T) {
	c, s := connect(t, defaultLimits, "item/fileChange/requestApproval")
	done := ask(background(t), c, "turn/start", nil)
	s.hear()
	s.say(
		`{"method":"turn/started","params":{"threadId":"t","turn":{"id":"u"}}}`,
		`{"method":"item/started","params":{"threadId":"t","turnId":"u","item":{"id":"file"}}}`,
		`{"id":"ask","method":"item/fileChange/requestApproval","params":{"threadId":"t","turnId":"u","itemId":"file"}}`,
		`{"id":1,"result":{"turn":{"id":"u"}}}`,
	)
	// The reply comes through although nobody has read the events.
	if got := <-done; got.err != nil || got.result != `{"turn":{"id":"u"}}` {
		t.Fatalf("got %+v", got)
	}
	for _, method := range []string{"turn/started", "item/started", "item/fileChange/requestApproval"} {
		m := next(t, c)
		if m.Method != method || m.ThreadID != "t" || m.TurnID != "u" {
			t.Fatalf("got %+v, want %s", m, method)
		}
		if (m.Request != nil) != (method == "item/fileChange/requestApproval") {
			t.Fatalf("%s: request %v", method, m.Request)
		}
	}
}

func TestUnknownServerRequestGetsAnError(t *testing.T) {
	c, s := connect(t, defaultLimits, "known")
	s.say(`{"id":7,"method":"new/thing","params":{"threadId":"t"}}`, `{"id":8,"method":"known"}`)
	s.expect(`{"id":7,"error":{"code":-32601,"message":"unsupported method: new/thing"}}`)
	if m := next(t, c); m.Method != "known" || m.Request == nil {
		t.Fatalf("got %+v", m)
	}
	if c.Err() != nil {
		t.Fatal(c.Err())
	}
}

func TestServerRequestTakesOneAnswerWithItsOwnID(t *testing.T) {
	c, s := connect(t, defaultLimits, "ask")
	s.say(`{"id":"a-1","method":"ask"}`, `{"id":9007199254740993,"method":"ask"}`, `{"id":0,"method":"ask"}`)
	first, second, third := next(t, c).Request, next(t, c).Request, next(t, c).Request

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := first.Respond(canceled, nil); !errors.Is(err, ErrNotSent) {
		t.Fatalf("got %v, want not sent", err)
	}
	// Nothing was sent, so the request is still open.
	if err := first.Respond(background(t), map[string]string{"decision": "accept"}); err != nil {
		t.Fatal(err)
	}
	s.expect(`{"id":"a-1","result":{"decision":"accept"}}`)
	if err := first.Reject(background(t), 1, "late"); !errors.Is(err, ErrAnswered) {
		t.Fatalf("got %v, want already answered", err)
	}
	if err := second.Reject(background(t), 5, "no"); err != nil {
		t.Fatal(err)
	}
	s.expect(`{"id":9007199254740993,"error":{"code":5,"message":"no"}}`)
	if err := third.Respond(background(t), nil); err != nil {
		t.Fatal(err)
	}
	s.expect(`{"id":0,"result":null}`)
}

func TestOtherThreadsEventsAreIgnoredButNotTheirRequests(t *testing.T) {
	c, s := connect(t, defaultLimits, "ask")
	done := ask(background(t), c, "thread/start", nil)
	s.hear()
	s.say(
		`{"method":"thread/started","params":{"thread":{"id":"other"}}}`,
		`{"method":"thread/started","params":{"thread":{"id":"mine"}}}`,
		`{"method":"turn/completed","params":{"threadId":"other","turn":{"id":"x"}}}`,
		`{"method":"account/updated","params":{}}`,
		`{"id":1,"method":"ask","params":{"threadId":"other"}}`,
		`{"method":"item/started","params":{"threadId":"mine"}}`,
		`{"id":1,"result":{}}`,
	)
	if got := <-done; got.err != nil {
		t.Fatal(got.err)
	}
	// The thread is known only now; it applies to what already waits.
	c.Follow("mine")
	for _, want := range []string{"thread/started mine", "account/updated ", "ask other", "item/started mine"} {
		if m := next(t, c); m.Method+" "+m.ThreadID != want {
			t.Fatalf("got %q, want %q", m.Method+" "+m.ThreadID, want)
		}
	}
}

func TestLostPipeFailsEveryWaitingRequestAtOnce(t *testing.T) {
	c, s := connect(t, defaultLimits)
	const count = 50
	var waiting []<-chan outcome
	for range count {
		waiting = append(waiting, ask(context.Background(), c, "wait", nil)) // no deadline
	}
	for range count {
		s.hear()
	}
	s.say(`{"method":"last"}`)
	_ = s.out.Close()
	for _, done := range waiting {
		select {
		case got := <-done:
			wantLost(t, got.err, io.EOF)
			if errors.Is(got.err, ErrNotSent) {
				t.Fatalf("a sent request was called not sent: %v", got.err)
			}
		case <-time.After(patience):
			t.Fatal("a request still waits after the pipe was lost")
		}
	}
	if m := next(t, c); m.Method != "last" {
		t.Fatalf("got %+v", m)
	}
	_, err := c.Next(background(t))
	wantLost(t, err, io.EOF)
	_, err = c.Request(context.Background(), "late", nil)
	wantLost(t, err, ErrNotSent)
	wantLost(t, c.Notify(context.Background(), "late", nil), ErrNotSent)
}

// Requests that start while the pipe breaks must end as well.
func TestRequestsRacingTheLossDoNotHang(t *testing.T) {
	for range 50 {
		c, s := connect(t, defaultLimits)
		var group sync.WaitGroup
		for range 8 {
			group.Go(func() {
				if _, err := c.Request(context.Background(), "race", nil); !errors.Is(err, ErrLost) {
					t.Errorf("got %v", err)
				}
			})
		}
		group.Go(func() { _ = s.out.Close() })
		ended := make(chan struct{})
		go func() { group.Wait(); close(ended) }()
		select {
		case <-ended:
		case <-time.After(patience):
			t.Fatal("a request still waits after the pipe was lost")
		}
	}
}

func TestReplyJustBeforeTheLossWins(t *testing.T) {
	for range 100 {
		c, s := connect(t, defaultLimits)
		done := ask(background(t), c, "a", nil)
		s.hear()
		s.say(`{"id":1,"result":"ok"}`)
		_ = s.out.Close()
		if got := <-done; got.err != nil || got.result != `"ok"` {
			t.Fatalf("got %+v", got)
		}
	}
}

func TestBrokenStdinFailsRequestsAndKeepsTheLastEvents(t *testing.T) {
	c, s := connect(t, defaultLimits)
	waiting := ask(context.Background(), c, "wait", nil)
	s.hear()
	_ = s.in.Close()
	if err := c.Notify(background(t), "a", nil); !errors.Is(err, ErrNotSent) || !errors.Is(err, ErrLost) {
		t.Fatalf("got %v, want nothing sent", err)
	}
	got := <-waiting
	wantLost(t, got.err, ErrLost)
	if errors.Is(got.err, ErrNotSent) {
		t.Fatalf("a sent request was called not sent: %v", got.err)
	}
	// More unknown requests than can wait: they must not cut the events off.
	for range defaultLimits.unsent + 10 {
		s.say(`{"id":1,"method":"unknown"}`)
	}
	s.say(`{"method":"turn/completed","params":{"threadId":"t"}}`)
	if m := next(t, c); m.Method != "turn/completed" {
		t.Fatalf("got %+v", m)
	}
	_ = s.out.Close()
	_, err := c.Next(background(t))
	wantLost(t, err, ErrLost)
}

func TestCloseReleasesEveryone(t *testing.T) {
	c, s := connect(t, defaultLimits)
	waiting := ask(context.Background(), c, "wait", nil)
	s.hear()
	reader := make(chan error, 1)
	go func() {
		_, err := c.Next(context.Background())
		reader <- err
	}()
	// The server keeps stdout open, as a process it left behind would.
	c.Close()
	c.Close()
	wantLost(t, (<-waiting).err, ErrClosed)
	select {
	case err := <-reader:
		wantLost(t, err, ErrClosed)
	case <-time.After(patience):
		t.Fatal("Next still waits after Close")
	}
	if _, err := s.got.ReadString('\n'); err != io.EOF {
		t.Fatalf("stdin was not closed: %v", err)
	}
	// A server that still writes is not blocked by a full pipe.
	wrote := make(chan struct{})
	go func() { s.say("x", strings.Repeat("x", 1<<20)); close(wrote) }()
	select {
	case <-wrote:
	case <-time.After(patience):
		t.Fatal("the server hangs on its output after Close")
	}
}

func TestOversizedFrameEndsTheConnection(t *testing.T) {
	small := limits{frame: 100, unread: 1 << 20, unsent: 4}
	line := func(size int) string {
		const head, tail = `{"method":"`, `"}`
		return head + strings.Repeat("m", size-len(head)-len(tail)) + tail
	}
	t.Run("at the limit", func(t *testing.T) {
		c, s := connect(t, small)
		s.say(line(100), `{"method":"after"}`)
		next(t, c)
		if m := next(t, c); m.Method != "after" {
			t.Fatalf("got %+v", m)
		}
	})
	t.Run("over the limit", func(t *testing.T) {
		c, s := connect(t, small)
		waiting := ask(context.Background(), c, "wait", nil)
		s.hear()
		s.say(`{"method":"before"}`, line(101), `{"id":1,"result":1}`)
		wantLost(t, (<-waiting).err, ErrFrameTooLarge)
		if m := next(t, c); m.Method != "before" {
			t.Fatalf("got %+v", m)
		}
		_, err := c.Next(background(t))
		wantLost(t, err, ErrFrameTooLarge)
	})
	t.Run("without an end", func(t *testing.T) {
		c, s := connect(t, small)
		if _, err := s.out.WriteString(strings.Repeat("x", 4096)); err != nil {
			t.Fatal(err)
		}
		waitLost(t, c)
		wantLost(t, c.Err(), ErrFrameTooLarge)
	})
}

func TestBrokenMessagesEndTheConnection(t *testing.T) {
	for _, line := range []string{
		`warning: not JSON`,
		`[]`,
		`null`,
		`{}`,
		`{"id":1}`,
		`{"id":1,"result":1,"error":{"code":1,"message":"both"}}`,
		`{"id":1,"error":"text"}`,
		`{"id":1,"method":"a","result":1}`,
		`{"id":null,"method":"a"}`,
		`{"id":1.5,"method":"a"}`,
		`{"id":{},"method":"a"}`,
		`{"id":"` + strings.Repeat("i", maxID) + `","method":"a"}`,
		`{"id":2,"result":1}`,
		`{"id":"1","result":1}`,
		`{"id":null,"error":{"code":-32700,"message":"parse error"}}`,
	} {
		t.Run(line, func(t *testing.T) {
			c, s := connect(t, defaultLimits)
			waiting := ask(context.Background(), c, "wait", nil)
			s.hear()
			s.say(line)
			select {
			case got := <-waiting:
				wantLost(t, got.err, ErrProtocol)
			case <-time.After(patience):
				t.Fatal("the request still waits after a broken message")
			}
		})
	}
}

func TestMessageCutByTheLossIsNotDelivered(t *testing.T) {
	c, s := connect(t, defaultLimits)
	if _, err := s.out.WriteString(`{"method":"turn/completed","params":{"thr`); err != nil {
		t.Fatal(err)
	}
	_ = s.out.Close()
	_, err := c.Next(background(t))
	wantLost(t, err, ErrLost)
}

func TestGivenUpRequestDropsItsLateReply(t *testing.T) {
	c, s := connect(t, defaultLimits)
	ctx, cancel := context.WithCancel(context.Background())
	done := ask(ctx, c, "slow", nil)
	s.hear()
	cancel()
	got := <-done
	if !errors.Is(got.err, context.Canceled) || errors.Is(got.err, ErrNotSent) || errors.Is(got.err, ErrLost) {
		t.Fatalf("got %v, want an unknown outcome", got.err)
	}
	after := ask(background(t), c, "b", nil)
	s.hear()
	s.say(`{"id":1,"result":"late"}`, `{"id":2,"result":"b"}`)
	if got := <-after; got.err != nil || got.result != `"b"` {
		t.Fatalf("got %+v", got)
	}
}

// blockedStdin never accepts a byte until it is closed.
type blockedStdin struct {
	entered chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func (b *blockedStdin) Write([]byte) (int, error) {
	close(b.entered)
	<-b.closed
	return 1, io.ErrClosedPipe
}

func (b *blockedStdin) Close() error {
	b.once.Do(func() { close(b.closed) })
	return nil
}

func TestServerThatStopsReading(t *testing.T) {
	stdin := &blockedStdin{entered: make(chan struct{}), closed: make(chan struct{})}
	stdout, serverOut := io.Pipe()
	defer serverOut.Close()
	c := newClient(stdin, stdout, limits{frame: 1 << 10, unread: 1 << 10, unsent: 2}, nil)
	defer c.Close()

	stuck := ask(context.Background(), c, "stuck", nil)
	<-stdin.entered
	// Behind it, a message that is given up was never sent.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := c.Request(ctx, "queued", nil); !errors.Is(err, ErrNotSent) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want not sent", err)
	}
	queuedCall := ask(context.Background(), c, "queued", nil)
	for len(c.out) < 2 {
		time.Sleep(time.Millisecond)
	}
	if _, err := c.Request(context.Background(), "too many", nil); !errors.Is(err, ErrNotSent) {
		t.Fatalf("got %v, want not sent", err)
	}
	if c.Err() != nil {
		t.Fatal("a busy connection was ended by its owner's own request")
	}
	// The server still asks, and the answers pile up: that is not endless.
	if _, err := io.WriteString(serverOut, `{"id":1,"method":"unknown"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	got := <-stuck
	wantLost(t, got.err, ErrBacklog)
	if errors.Is(got.err, ErrNotSent) {
		t.Fatalf("a message being written was called not sent: %v", got.err)
	}
	got = <-queuedCall
	wantLost(t, got.err, ErrNotSent)
}

func TestUnreadMessagesAreBoundedAndNeverSkipped(t *testing.T) {
	c, s := connect(t, limits{frame: 4096, unread: 4 * (messageOverhead + len(`{"method":"0"}`)), unsent: 4})
	for i := range 6 {
		s.say(fmt.Sprintf(`{"method":"%d"}`, i))
	}
	waitLost(t, c)
	for i := range 4 {
		if m := next(t, c); m.Method != fmt.Sprint(i) {
			t.Fatalf("got %+v, want %d", m, i)
		}
	}
	_, err := c.Next(background(t))
	wantLost(t, err, ErrBacklog)

	// Every byte counts, whichever field holds it.
	c, s = connect(t, limits{frame: 4096, unread: 4096, unsent: 4})
	long := `{"method":"` + strings.Repeat("m", 3000) + `"}`
	s.say(long, long)
	waitLost(t, c)
	wantLost(t, c.Err(), ErrBacklog)

	// One message over the whole limit still passes when nothing else waits.
	c, s = connect(t, limits{frame: 4096, unread: 1, unsent: 4})
	s.say(`{"method":"one"}`)
	next(t, c)
	s.say(`{"method":"two"}`)
	if m := next(t, c); m.Method != "two" {
		t.Fatalf("got %+v", m)
	}
}

func TestTwoReadersBothWakeForTwoMessages(t *testing.T) {
	c, s := connect(t, defaultLimits)
	for round := range 500 {
		read := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := c.Next(context.Background())
				read <- err
			}()
		}
		s.say(`{"method":"a"}`, `{"method":"b"}`)
		for range 2 {
			select {
			case err := <-read:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(patience):
				t.Fatalf("round %d: a reader sleeps although a message waits", round)
			}
		}
	}
}

func TestParametersThatCannotBeWrittenAreNotSent(t *testing.T) {
	c, _ := connect(t, defaultLimits)
	if _, err := c.Request(background(t), "a", func() {}); !errors.Is(err, ErrNotSent) {
		t.Fatalf("got %v", err)
	}
	if err := c.Notify(background(t), "a", json.RawMessage(`{`)); !errors.Is(err, ErrNotSent) {
		t.Fatalf("got %v", err)
	}
}

const fakeServerEnv = "MARSHAL_TEST_SYNTHETIC_CODEX_SERVER"

func TestMain(m *testing.M) {
	if os.Getenv(fakeServerEnv) != "" {
		// Logs the unrelated failure of a plugin, reads one request and dies.
		fmt.Fprintln(os.Stderr, "ERROR plugin prewarm failed: HTTP 401 Unauthorized")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		os.Exit(3)
	}
	os.Exit(m.Run())
}

func TestUnrelated401OnStderrIsNotASignInFailure(t *testing.T) {
	server := exec.CommandContext(background(t), os.Args[0])
	server.Env = append(os.Environ(), fakeServerEnv+"=1")
	var stderr strings.Builder
	server.Stderr = &stderr
	stdin, err := server.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	c := New(stdin, stdout)
	defer c.Close()
	_, failed := c.Request(context.Background(), "thread/start", nil)
	wantLost(t, failed, ErrLost)
	exit := server.Wait()
	if exit == nil || !strings.Contains(stderr.String(), "401 Unauthorized") {
		t.Fatalf("the synthetic server did not fail as planned: %v, %q", exit, stderr.String())
	}
	// This is how the process error reaches a caller: with the log's last line.
	if err := errors.Join(failed, fmt.Errorf("%w: %s", exit, stderr.String())); SignInFailure(err) {
		t.Fatalf("taken for a sign-in failure: %v", err)
	}
}
