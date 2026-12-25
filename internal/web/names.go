package web

import "github.com/Zen1th53/marshal/internal/web/sections"

// What the sections beside the conversation need and speak.
type (
	ConversationNeeds = sections.ConversationNeeds
	SettingsNeeds     = sections.SettingsNeeds
	Look              = sections.Look
	SettingGroup      = sections.SettingGroup
	Setting           = sections.Setting
	SettingPart       = sections.SettingPart
	SettingOption     = sections.SettingOption
	SettingItem       = sections.SettingItem
	SettingPast       = sections.SettingPast
	WorkNeeds         = sections.WorkNeeds
	WorkWith          = sections.WorkWith
	WorkInTheWay      = sections.WorkInTheWay
	WorkFile          = sections.WorkFile
	Function          = sections.Function
	Preparable        = sections.Preparable
	Task              = sections.Task
	WorkEvent         = sections.WorkEvent
	WorkActivity      = sections.WorkActivity
	WorkQuestion      = sections.WorkQuestion
	WorkChoice        = sections.WorkChoice
	WorkButton        = sections.WorkButton
	Run               = sections.Run
	Review            = sections.Review
	WorkFinding       = sections.WorkFinding
	Diff              = sections.Diff
	Changed           = sections.Changed
	WorkLine          = sections.WorkLine
	Delivery          = sections.Delivery
	Departure         = sections.Departure
	OwnChanges        = sections.OwnChanges
	OwnReview         = sections.OwnReview
	WorkDropped       = sections.WorkDropped
	WorkStep          = sections.WorkStep
	WorkMode          = sections.WorkMode
	WorkLimit         = sections.WorkLimit
	WorkJob           = sections.WorkJob
	WorkCheck         = sections.WorkCheck
	WorkGoal          = sections.WorkGoal
	Leftover          = sections.Leftover
	LeftoversRemoved  = sections.LeftoversRemoved
	WorkBranch        = sections.WorkBranch
	MapNeeds          = sections.MapNeeds
	IndexLine         = sections.IndexLine
	MapLook           = sections.MapLook
	Drawing           = sections.Drawing
	MapBox            = sections.MapBox
	MapLine           = sections.MapLine
	MapArea           = sections.MapArea
	MapRevision       = sections.MapRevision
	PartFunction      = sections.PartFunction
	Course            = sections.Course
	CourseStep        = sections.CourseStep
	CourseWay         = sections.CourseWay
	MapEvent          = sections.MapEvent
	MapActivity       = sections.MapActivity
	MapQuestion       = sections.MapQuestion
	MapChoice         = sections.MapChoice
	Selection         = sections.Selection
	Pointed           = sections.Pointed
	MapReport         = sections.MapReport
	MapPartRead       = sections.MapPartRead
	MapProblem        = sections.MapProblem
	MapBuilder        = sections.MapBuilder
	MapFinding        = sections.MapFinding
	MapAnswer         = sections.MapAnswer
	MapPlace          = sections.MapPlace
	MemoryNeeds       = sections.MemoryNeeds
	Memory            = sections.Memory
	Candidate         = sections.Candidate
	MemoryChoice      = sections.MemoryChoice
	MemoryText        = sections.MemoryText
	MemoryStep        = sections.MemoryStep
	MemoryGone        = sections.MemoryGone
	MemoryInFile      = sections.MemoryInFile
	MemoryHidden      = sections.MemoryHidden
	InstallNeeds      = sections.InstallNeeds
	Check             = sections.Check
	InventoryLine     = sections.InventoryLine
	InstallButton     = sections.InstallButton
	Update            = sections.Update
	UpdateLine        = sections.UpdateLine
	Report            = sections.Report
	Field             = sections.Field
	CrashQuestion     = sections.CrashQuestion
	InstallChoice     = sections.InstallChoice
	Outcome           = sections.Outcome
	SentReport        = sections.SentReport
	Folder            = sections.Folder
	FoldersInside     = sections.FoldersInside
	LogsNeeds         = sections.LogsNeeds
	LogLine           = sections.LogLine
	LimitsNeeds       = sections.LimitsNeeds
	Account           = sections.Account
	LimitSpan         = sections.LimitSpan
	TeamNeeds         = sections.TeamNeeds
	TeamEngine        = sections.TeamEngine
	SignInWay         = sections.SignInWay
	EngineSkill       = sections.EngineSkill
	TeamButton        = sections.TeamButton
	ComputerNeeds     = sections.ComputerNeeds
	Reading           = sections.Reading
	ComputerWarning   = sections.ComputerWarning
	Space             = sections.Space
	CopiesNeeds       = sections.CopiesNeeds
	ProjectCopy       = sections.ProjectCopy
	Browsers          = sections.Browsers
)

// The kinds and states of these sections.
const (
	SettingChoose    = sections.SettingChoose
	SettingOnOff     = sections.SettingOnOff
	SettingItems     = sections.SettingItems
	WorkTextPiece    = sections.WorkTextPiece
	WorkThinking     = sections.WorkThinking
	WorkActivityStep = sections.WorkActivityStep
	WorkAsked        = sections.WorkAsked
	WorkProgress     = sections.WorkProgress
	WorkFinished     = sections.WorkFinished
	WorkFailed       = sections.WorkFailed
	WorkToDo         = sections.WorkToDo
	WorkHelpers      = sections.WorkHelpers
	WorkModeIs       = sections.WorkModeIs
	CheckPassed      = sections.CheckPassed
	CheckFailed      = sections.CheckFailed
	CheckNotRun      = sections.CheckNotRun
	StepFolder       = sections.StepFolder
	StepIdentity     = sections.StepIdentity
	RunRunning       = sections.RunRunning
	RunFinished      = sections.RunFinished
	RunStopped       = sections.RunStopped
	RunFailed        = sections.RunFailed
	RunAccepted      = sections.RunAccepted
	RunDeclined      = sections.RunDeclined
	MapTextPiece     = sections.MapTextPiece
	MapThinking      = sections.MapThinking
	MapActivityStep  = sections.MapActivityStep
	MapAsked         = sections.MapAsked
	MapProgress      = sections.MapProgress
	MapFinished      = sections.MapFinished
	MapFailed        = sections.MapFailed
	ProblemOpen      = sections.ProblemOpen
	ProblemPlanned   = sections.ProblemPlanned
	ProblemFixed     = sections.ProblemFixed
	SelectPart       = sections.SelectPart
	SelectLine       = sections.SelectLine
	SelectArea       = sections.SelectArea
	MemoryDecision   = sections.MemoryDecision
	MemoryFact       = sections.MemoryFact
	MemoryPreference = sections.MemoryPreference
	MemoryWarning    = sections.MemoryWarning
	NotKnown         = sections.NotKnown
	Yes              = sections.Yes
	No               = sections.No
)

// ErrNoMap says that nobody has drawn a map yet, ErrMapChanged that the user chose
// on an earlier revision. Return them, also wrapped, from the needs of the map.
var (
	ErrNoMap      = sections.ErrNoMap
	ErrMapChanged = sections.ErrMapChanged
)
