package webboard

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The showroom's scenes of Limits, This computer and Logs.

func (v *viewStage) window(name string, left int, in time.Duration, drives bool) vm.LimitRow {
	r := vm.LimitRow{Window: name, PercentLeft: left, ObservedAt: v.began.Add(-2 * time.Minute), Drives: drives}
	if in > 0 {
		r.ResetsAt = v.began.Add(in)
	}
	return r
}

func (v *viewStage) quota(provider, model, plan, email, from string, rows ...vm.LimitRow) vm.ProviderLimits {
	read := v.began.Add(-2 * time.Minute)
	return vm.ProviderLimits{Provider: provider, Model: model, State: vm.LimitUsable, Plan: plan, Email: email, Account: "synthetic-" + provider,
		Dispatch: true, OnlyAccount: true, From: from, AsOf: read, ReadAt: read, Rows: rows}
}

func showProvider(op, provider string) SettingCapability { return showCap(op, "team", provider) }

// showLimits is a computer with three engines, one of them with two accounts.
func showLimits(t *testing.T) *viewStage {
	talk := showManual(t)
	v := newViewStage(t, talk.board, string(marshal.WorkModeManual))
	v.thread = talk.thread
	hour, day := time.Hour, 24*time.Hour
	first := v.quota("codex", "gpt-6.2-sol", "Team", "dev…@example.com", "codex app-server",
		v.window("5h", 71, 3*hour+12*time.Minute, false), v.window("weekly", 34, 2*day+5*hour, true))
	first.Label, first.OnlyAccount, first.ResetCredits = "~/.codex", false, new(1)
	second := v.quota("codex", "gpt-6.2-sol", "Plus", "sam…@example.com", "codex app-server",
		v.window("5h", 96, 4*hour+40*time.Minute, true), v.window("weekly", 100, 6*day, false))
	second.Label, second.Account, second.OnlyAccount, second.Dispatch = "~/.codex-2", "synthetic-codex-2", false, false
	other := v.window("weekly", 88, 4*day, false)
	other.Family, other.OtherModel = "Claude and GPT", true
	v.board.Limits = []vm.ProviderLimits{
		v.quota("claude", "sonnet-5.6", "Max", "dev…@example.com", "claude /usage",
			v.window("5h", 58, 2*hour+41*time.Minute, true), v.window("weekly", 71, 3*day+7*hour, false)),
		first, second,
		v.quota("agy", "gemini-4-neon", "Pro", "", "agy /usage", v.window("weekly", 64, 4*day+2*hour, true), other),
		{Provider: "opencode", State: vm.LimitNotInstalled},
	}
	facts := func(version, auth string) *vm.ProviderFacts {
		return &vm.ProviderFacts{Installation: "installed", Version: version, SignIn: "signed in", AuthSource: auth,
			VerifiedAt: v.began.Add(-3 * hour), VerifiedTill: v.began.Add(21 * hour)}
	}
	v.board.Workers = []vm.Worker{
		{Provider: "claude", LeftPct: 58, SignedIn: true, Installed: true, Tag: "ready", TagTone: vm.ToneOK, Facts: facts("2.1.212", "its own sign-in")},
		{Provider: "codex", LeftPct: 34, SignedIn: true, Installed: true, Tag: "ready", TagTone: vm.ToneOK, Facts: facts("0.148.0", "its own sign-in")},
		{Provider: "agy", LeftPct: 64, SignedIn: true, Installed: true, Tag: "ready", TagTone: vm.ToneOK, Facts: facts("1.9.3", "its own sign-in")},
		{Provider: "opencode", LeftPct: -1, Tag: "not installed"},
	}
	v.caps = []SettingCapability{showProvider("team/provider.verify", "claude"), showProvider("team/provider.verify", "codex"), showProvider("team/provider.verify", "agy")}
	return v
}

func showLimitViews(t *testing.T) []*showView {
	var out []*showView
	add := func(v *viewStage, id, title string) { out = append(out, v.view("limits", id, title)) }
	add(showLimits(t), "limits", "Limits: every engine has room")

	v := showLimits(t)
	claude, codex := &v.board.Limits[0], &v.board.Limits[1]
	claude.State, claude.Reason = vm.LimitOut, "its 5-hour limit is used up"
	v.board.Marshal.Limit5hPct, v.board.Marshal.WeeklyPct = 0, 22
	claude.Rows = []vm.LimitRow{v.window("5h", 0, 65*time.Minute, true), v.window("weekly", 22, 3*24*time.Hour, false)}
	codex.Rows = []vm.LimitRow{v.window("5h", 44, 3*time.Hour, false), v.window("weekly", 12, 53*time.Hour, true)}
	v.board.Limits = append(v.board.Limits[:2], v.board.Limits[3:]...)
	codex.OnlyAccount = true
	v.caps = append(v.caps, showProvider("team/provider.route-around", "claude"))
	add(v, "limits-low", "Limits: one is used up, one runs low")

	v = showLimits(t)
	old := v.began.Add(-5 * time.Hour)
	v.board.Limits[0].AsOf, v.board.Limits[0].ReadAt, v.board.Limits[0].Stale, v.board.Limits[0].Err = old, old, true, "the program did not answer"
	v.board.Limits[1] = vm.ProviderLimits{Provider: "codex", State: vm.LimitNotChecked, Account: "synthetic-codex", OnlyAccount: true, Dispatch: true}
	v.board.Limits[3] = vm.ProviderLimits{Provider: "agy", State: vm.LimitNotSignedIn, Account: "synthetic-agy", OnlyAccount: true, Dispatch: true}
	v.board.Limits = append(v.board.Limits[:2], v.board.Limits[3:]...)
	v.board.Workers[2].SignedIn, v.board.Workers[2].Facts = false, nil
	v.caps = append(v.caps, showProvider("team/provider.signin.start", "agy"))
	add(v, "limits-unknown", "Limits: an old reading, none yet, not signed in")

	v = showLimits(t)
	v.caps = nil
	for i, id := range []string{"claude", "codex", "agy"} {
		v.board.Limits[i] = vm.ProviderLimits{Provider: id, State: vm.LimitNotSignedIn, Account: "synthetic-" + id, OnlyAccount: true, Dispatch: true}
		v.board.Workers[i].SignedIn, v.board.Workers[i].Facts = false, nil
		v.caps = append(v.caps, showProvider("team/provider.signin.start", id))
	}
	v.board.Limits = v.board.Limits[:3]
	add(v, "limits-signed-out", "Limits: nobody is signed in")

	v = showLimits(t)
	v.board.Limits, v.board.Workers, v.board.Marshal, v.caps = nil, nil, vm.Marshal{}, nil
	add(v, "limits-empty", "Limits: no engine reported")
	return out
}

func showHostViews(t *testing.T) []*showView {
	const gb = 1_000_000_000
	stage := func(s vm.System) *viewStage {
		talk := showManual(t)
		v := newViewStage(t, talk.board, string(marshal.WorkModeManual))
		v.thread = talk.thread
		v.board.System, v.board.Top.Workers, v.board.Top.Reviewing, v.board.Top.Version = s, 2, 1, "1.1.0"
		return v
	}
	calm := vm.System{CPUPct: 34, MemPct: 52, DiskPct: 58, TempC: 61, Memory: vm.Space{Used: 33 * gb, Total: 64 * gb}, Disk: vm.Space{Used: 580 * gb, Total: 1000 * gb}}
	hot := vm.System{CPUPct: 97, MemPct: 88, DiskPct: 96, TempC: 94, Memory: vm.Space{Used: 56 * gb, Total: 64 * gb}, Disk: vm.Space{Used: 960 * gb, Total: 1000 * gb},
		ThermalGuard: true, ThermalCap: 2, LowDisk: true}
	newer, cut := calm, calm
	newer.UpdateAvailable = "1.1.1"
	cut.MCPFailed, cut.MCPFailure = true, "The Marshal chat lost its MCP connection."
	update := stage(newer)
	install := showCap("team/update.install", "team", "marshal")
	install.Values = []string{"1.1.1"}
	update.caps = []SettingCapability{install}
	lost := stage(cut)
	lost.caps = []SettingCapability{showCap("team/tools.reconnect", "team", "marshal-tools")}
	return []*showView{
		stage(calm).view("host", "host", "This computer: two workers build"),
		stage(hot).view("host", "host-hot", "This computer: hot, and the disk nearly full"),
		update.view("host", "host-newer", "This computer: a newer Marshal"),
		lost.view("host", "host-cut", "This computer: a connection failed"),
		stage(vm.System{CPUPct: -1, MemPct: -1, DiskPct: -1, TempC: -1}).view("host", "host-unknown", "This computer: no reading"),
	}
}

func showLogViews(t *testing.T) []*showView {
	fill := func(v *viewStage) {
		at := func(ago time.Duration) time.Time { return v.began.Add(-ago) }
		v.board.Activity = []vm.Event{ // newest first
			{ID: "e9", At: at(70 * time.Second), Last: at(70 * time.Second), Kind: "review", Task: "T06", Branch: "marshal/t06", Text: "Claude reads “Remind me one day before”", Tone: vm.ToneInfo},
			{ID: "e8", At: at(3 * time.Minute), Last: at(3 * time.Minute), Kind: "signal", Task: "T06", Branch: "marshal/t06", Text: "Antigravity handed in “Remind me one day before”", Detail: "2 files, 58 lines added", Tone: vm.ToneOK},
			{ID: "e7", At: at(8 * time.Minute), Last: at(5 * time.Minute), Kind: "signal", Task: "T03", Branch: "marshal/t03", Text: "npm test: 1 of 34 failed", Detail: "list_test.js: a done task is not late\nexpected false, got true", Tone: vm.ToneBad, Count: 3},
			{ID: "e6", At: at(17 * time.Minute), Last: at(17 * time.Minute), Kind: "review", Task: "T03", Branch: "marshal/t03", Text: "Claude sent “Show late tasks first” back", Detail: "A task that is done but late is still shown first.", Tone: vm.ToneWarn},
			{ID: "e5", At: at(34 * time.Minute), Last: at(34 * time.Minute), Kind: "merge", Task: "T02", Text: "“Say when a task is late” is on your branch", Tone: vm.ToneOK},
			{ID: "e4", At: at(38 * time.Minute), Last: at(38 * time.Minute), Kind: "merge", Task: "T01", Text: "“Save a due date with a task” is on your branch", Tone: vm.ToneOK},
			{ID: "e3", At: at(42 * time.Minute), Last: at(42 * time.Minute), Kind: "plan", Text: "You accepted a plan with 8 tasks", Tone: vm.ToneInfo},
		}
		v.board.Steps = vm.Steps{Items: []vm.Step{
			{At: at(41 * time.Minute), Kind: "assign", Text: "gave T01 to Claude"},
			{At: at(43 * time.Minute), Kind: "read", Text: "read tasks/task.go and tasks/store.go"},
		}}
	}
	var out []*showView
	v := showWork(t)
	fill(v)
	out = append(out, v.view("logs", "logs", "Logs: new lines arrive"))
	for i, e := range []vm.Event{
		{Kind: "signal", Task: "T04", Branch: "marshal/t04", Text: "Claude runs npm test", Tone: vm.ToneInfo},
		{Kind: "signal", Task: "T04", Branch: "marshal/t04", Text: "npm test: 36 passed", Tone: vm.ToneOK},
		{Kind: "review", Task: "T06", Branch: "marshal/t06", Text: "Claude accepted “Remind me one day before”", Detail: "The reminder comes once, and a changed date moves it.", Tone: vm.ToneOK},
		{Kind: "signal", Task: "T05", Branch: "marshal/t05", Text: "Codex has been quiet for 2 minutes", Tone: vm.ToneWarn},
		{Kind: "signal", Task: "T05", Branch: "marshal/t05", Text: "Codex edits transfer/import_test.go", Tone: vm.ToneInfo},
	} {
		v.after(2500, func() {
			e.ID, e.At, e.Last = "n"+string(rune('1'+i)), v.at(), v.at()
			v.board.Activity = append([]vm.Event{e}, v.board.Activity...)
		})
	}

	v = showWork(t)
	v.board.Tasks, v.board.Lanes, v.board.Activity, v.board.Steps, v.board.Top.Run, v.board.CurrentRunID, v.caps = nil, vm.Lanes{}, nil, vm.Steps{}, "", "", nil
	v.board.Plan, v.board.Top.Workers, v.board.Top.Reviewing, v.board.Top.State = vm.Plan{}, 0, 0, "READY"
	return append(out, v.view("logs", "logs-empty", "Logs: nothing happened yet"))
}
