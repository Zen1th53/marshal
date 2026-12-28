package sections

import (
	"github.com/Zen1th53/marshal/internal/web/sections/architecture"
	"github.com/Zen1th53/marshal/internal/web/sections/computer"
	"github.com/Zen1th53/marshal/internal/web/sections/conversation"
	"github.com/Zen1th53/marshal/internal/web/sections/copies"
	"github.com/Zen1th53/marshal/internal/web/sections/limits"
	"github.com/Zen1th53/marshal/internal/web/sections/logs"
	"github.com/Zen1th53/marshal/internal/web/sections/memory"
	"github.com/Zen1th53/marshal/internal/web/sections/report"
	"github.com/Zen1th53/marshal/internal/web/sections/settings"
	"github.com/Zen1th53/marshal/internal/web/sections/tasks"
	"github.com/Zen1th53/marshal/internal/web/sections/team"
	"github.com/Zen1th53/marshal/internal/web/sections/tree"
)

// What the sections beside the conversation need and speak, under the names the
// head passes up. The root sets them; everything is explained where it is made.
type (
	ConversationNeeds = conversation.Needs
	SettingsNeeds     = settings.Needs
	Look              = settings.Look
	SettingGroup      = settings.Group
	Setting           = settings.Setting
	SettingPart       = settings.Part
	SettingOption     = settings.Option
	SettingItem       = settings.Item
	SettingPast       = settings.Past
	WorkNeeds         = tasks.Needs
	WorkWith          = tasks.With
	WorkInTheWay      = tasks.InTheWay
	WorkFile          = tasks.File
	Function          = tasks.Function
	Preparable        = tasks.Preparable
	Task              = tasks.Task
	WorkEvent         = tasks.Event
	WorkActivity      = tasks.Activity
	WorkQuestion      = tasks.Question
	WorkChoice        = tasks.Choice
	WorkButton        = tasks.Button
	Run               = tasks.Run
	Review            = tasks.Review
	WorkFinding       = tasks.Finding
	Diff              = tasks.Diff
	Changed           = tasks.Changed
	WorkLine          = tasks.Line
	Delivery          = tasks.Delivery
	Departure         = tasks.Departure
	OwnChanges        = tasks.OwnChanges
	OwnReview         = tasks.OwnReview
	WorkDropped       = tasks.Dropped
	WorkStep          = tasks.Step
	WorkMode          = tasks.Mode
	WorkLimit         = tasks.Limit
	WorkAccount       = tasks.Account
	WorkAdvice        = tasks.Advice
	WorkJob           = tasks.Job
	WorkCheck         = tasks.Check
	WorkGoal          = tasks.Goal
	Leftover          = tasks.Leftover
	LeftoversRemoved  = tasks.Removed
	WorkBranch        = tasks.Branch
	TreeNeeds         = tree.Needs
	TreeState         = tree.State
	TreeOffer         = tree.Offer
	TreeStudy         = tree.Study
	TreeProposal      = tree.Proposal
	TreePlan          = tree.Plan
	TreeQuestion      = tree.Question
	TreeChoice        = tree.Choice
	TreeSuggestion    = tree.Suggestion
	TreeAction        = tree.Action
	TreeCheck         = tasks.TreeCheck
	TreeFinding       = tasks.TreeFinding
	MapNeeds          = architecture.Needs
	IndexLine         = architecture.IndexLine
	MapLook           = architecture.Look
	Drawing           = architecture.Drawing
	MapBox            = architecture.Box
	MapLine           = architecture.Line
	MapArea           = architecture.Area
	MapRevision       = architecture.Revision
	PartFunction      = architecture.PartFunction
	Course            = architecture.Course
	CourseStep        = architecture.CourseStep
	CourseWay         = architecture.CourseWay
	MapEvent          = architecture.Event
	MapActivity       = architecture.Activity
	MapQuestion       = architecture.Question
	MapChoice         = architecture.Choice
	Selection         = architecture.Selection
	Pointed           = architecture.Pointed
	MapReport         = architecture.Report
	MapPartRead       = architecture.PartRead
	MapProblem        = architecture.Problem
	MapBuilder        = architecture.Builder
	MapFinding        = architecture.Finding
	MapAnswer         = architecture.Answer
	MapPlace          = architecture.Place
	MemoryNeeds       = memory.Needs
	Memory            = memory.Memory
	Candidate         = memory.Candidate
	MemoryChoice      = memory.Choice
	MemoryText        = memory.Text
	MemoryStep        = memory.Step
	MemoryGone        = memory.Gone
	MemoryInFile      = memory.InFile
	MemoryHidden      = memory.Hidden
	InstallNeeds      = report.Needs
	Check             = report.Check
	InventoryLine     = report.InventoryLine
	InstallButton     = report.Button
	Update            = report.Update
	UpdateLine        = report.UpdateLine
	Report            = report.Prepared
	Field             = report.Field
	CrashQuestion     = report.CrashQuestion
	InstallChoice     = report.Choice
	Outcome           = report.Outcome
	SentReport        = report.Sent
	Folder            = report.Folder
	FoldersInside     = report.Inside
	LogsNeeds         = logs.Needs
	LogLine           = logs.Line
	LimitsNeeds       = limits.Needs
	Account           = limits.Account
	LimitSpan         = limits.Span
	TeamNeeds         = team.Needs
	TeamEngine        = team.Engine
	SignInWay         = team.Way
	EngineSkill       = team.Skill
	TeamButton        = team.Button
	ComputerNeeds     = computer.Needs
	Reading           = computer.Reading
	ComputerWarning   = computer.Warning
	ComputerRunning   = computer.Running
	ComputerFigure    = computer.Figure
	ComputerDevice    = computer.Device
	Space             = computer.Space
	CopiesNeeds       = copies.Needs
	ProjectCopy       = copies.Copy
	CopyFile          = copies.File
)

// The kinds and states of these sections.
const (
	SettingChoose    = settings.Choose
	SettingOnOff     = settings.OnOff
	SettingItems     = settings.Items
	WorkTextPiece    = tasks.TextPiece
	WorkThinking     = tasks.Thinking
	WorkActivityStep = tasks.ActivityStep
	WorkAsked        = tasks.Asked
	WorkProgress     = tasks.Progress
	WorkFinished     = tasks.Finished
	WorkFailed       = tasks.Failed
	WorkToDo         = tasks.ToDo
	WorkHelpers      = tasks.Helpers
	WorkModeIs       = tasks.ModeIs
	WorkAnswered     = tasks.Answered
	CheckPassed      = tasks.CheckPassed
	CheckFailed      = tasks.CheckFailed
	CheckNotRun      = tasks.CheckNotRun
	FigureCheck      = computer.FigureCheck
	FigureSilence    = computer.FigureSilence
	FigureLimit      = computer.FigureLimit
	FigureMemory     = computer.FigureMemory
	StepFolder       = report.StepFolder
	StepIdentity     = report.StepIdentity
	RunRunning       = tasks.RunRunning
	RunFinished      = tasks.RunFinished
	RunStopped       = tasks.RunStopped
	RunFailed        = tasks.RunFailed
	RunAccepted      = tasks.RunAccepted
	RunDeclined      = tasks.RunDeclined
	MapTextPiece     = architecture.TextPiece
	MapThinking      = architecture.Thinking
	MapActivityStep  = architecture.ActivityStep
	MapAsked         = architecture.Asked
	MapProgress      = architecture.Progress
	MapFinished      = architecture.Finished
	MapFailed        = architecture.Failed
	ProblemOpen      = architecture.ProblemOpen
	ProblemPlanned   = architecture.ProblemPlanned
	ProblemFixed     = architecture.ProblemFixed
	SelectPart       = architecture.SelectPart
	SelectLine       = architecture.SelectLine
	SelectArea       = architecture.SelectArea
	MemoryDecision   = memory.Decision
	MemoryFact       = memory.Fact
	MemoryPreference = memory.Preference
	MemoryWarning    = memory.Warning
	NotKnown         = team.Unknown
	Yes              = team.Yes
	No               = team.No
)

// ErrNoMap and ErrMapChanged are told apart from a failure. Return them, also
// wrapped.
var (
	ErrNoMap      = architecture.ErrNoMap
	ErrMapChanged = architecture.ErrMapChanged
)
