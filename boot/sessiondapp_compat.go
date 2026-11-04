package boot

import (
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// This file is the T1 compatibility edge for callers that still use boot's
// historical names. The concrete implementation lives only in sessiondapp.
type Store = sessiondapp.Store
type PluginStartup = sessiondapp.PluginStartup
type Health = sessiondapp.Health
type hostConnOptions = sessiondapp.HostConnOptions
type hostConn = sessiondapp.HostConn
type hostHelloInfo = sessiondapp.HostHelloInfo
type sessionToolRecordStore = sessiondapp.SessionToolRecordStore

type TurnRunner = sessiondapp.TurnRunner
type InflightStore = sessiondapp.InflightStore
type InflightMark = sessiondapp.InflightMark
type HostOptions = sessiondapp.HostOptions
type SessiondHost = sessiondapp.SessiondHost
type InvokeHandler = sessiondapp.InvokeHandler
type SessiondOptions = sessiondapp.SessiondOptions
type SessiondApp = sessiondapp.SessiondApp
type FileInflightStore = sessiondapp.FileInflightStore
type SessionAssembly = sessiondapp.SessionAssembly
type EngineTurnRunner = sessiondapp.EngineTurnRunner
type TurnRowWriter = sessiondapp.TurnRowWriter
type SessionPageReader = sessiondapp.SessionPageReader
type TeammateWiring = sessiondapp.TeammateWiring
type TeammateTurnRunner = sessiondapp.TeammateTurnRunner
type TeammateSite = sessiondapp.TeammateSite
type TeammateExecution = sessiondapp.TeammateExecution
type TeammateLease = sessiondapp.TeammateLease
type TeammateTask = sessiondapp.TeammateTask
type TeammateSpec = sessiondapp.TeammateSpec
type SubsessionProgressReporter = sessiondapp.SubsessionProgressReporter
type SubsessionReports = sessiondapp.SubsessionReports
type SubsessionSpawnerOptions = sessiondapp.SubsessionSpawnerOptions
type SubsessionSpawner = sessiondapp.SubsessionSpawner
type SubsessionRecordLedger = sessiondapp.SubsessionRecordLedger

const protoVersion = contracthub.ProtoVersion

const (
	SessiondRoleSession    = sessiondapp.SessiondRoleSession
	SessiondRoleSubsession = sessiondapp.SessiondRoleSubsession
	SessiondKindSubagent   = sessiondapp.SessiondKindSubagent
	SessiondKindTeammate   = sessiondapp.SessiondKindTeammate
	ToolsPolicyReadOnly    = sessiondapp.ToolsPolicyReadOnly
	ToolsPolicyReadWrite   = sessiondapp.ToolsPolicyReadWrite
	DefaultIdleSuspend     = sessiondapp.DefaultIdleSuspend
	InflightDirName        = sessiondapp.InflightDirName
	SpecHashPrefix         = sessiondapp.SpecHashPrefix
)

var (
	ErrRuntimeNotWired = sessiondapp.ErrRuntimeNotWired
	ErrHubUnreachable  = sessiondapp.ErrHubUnreachable
	ErrHubClosed       = sessiondapp.ErrHubClosed
	ErrHostStopped     = sessiondapp.ErrHostStopped
	ErrLeaseRevoked    = sessiondapp.ErrLeaseRevoked

	RunHost                         = sessiondapp.RunHost
	RunSessiond                     = sessiondapp.RunSessiond
	RunSessionAssembly              = sessiondapp.RunSessionAssembly
	ParseIdleSuspend                = sessiondapp.ParseIdleSuspend
	NewInflightMark                 = sessiondapp.NewInflightMark
	ReadInflight                    = sessiondapp.ReadInflight
	LoadTeammateSpec                = sessiondapp.LoadTeammateSpec
	ReadSystemPromptFile            = sessiondapp.ReadSystemPromptFile
	OwnerOnlyProblem                = sessiondapp.OwnerOnlyProblem
	OwnerOnlyEnforced               = sessiondapp.OwnerOnlyEnforced
	NewSubsessionProgressReporter   = sessiondapp.NewSubsessionProgressReporter
	NewSubsessionSpawner            = sessiondapp.NewSubsessionSpawner
	NewHealth                       = sessiondapp.NewHealth
	InitSkillSystem                 = sessiondapp.InitSkillSystem
	InitPluginSystem                = sessiondapp.InitPluginSystem
	ActivateDefaultPlugin           = sessiondapp.ActivateDefaultPlugin
	InitStore                       = sessiondapp.InitStore
	InitStoreScoped                 = sessiondapp.InitStoreScoped
	InitEngine                      = sessiondapp.InitEngine
	InitWorkspaceRepo               = sessiondapp.InitWorkspaceRepo
	InitSessionManager              = sessiondapp.InitSessionManager
	InitApplication                 = sessiondapp.InitApplication
	SetupPermissionGate             = sessiondapp.SetupPermissionGate
	MergePermissionConfig           = sessiondapp.MergePermissionConfig
	DefaultManualRules              = sessiondapp.DefaultManualRules
	LoadPermissionConfig            = sessiondapp.LoadPermissionConfig
	NewPermissionBridge             = sessiondapp.NewPermissionBridge
	ServicePorts                    = sessiondapp.ServicePorts
	BuildPermissionProposal         = sessiondapp.BuildPermissionProposal
	ApprovalInteractionView         = sessiondapp.ApprovalInteractionView
	SessionReadInvocations          = sessiondapp.SessionReadInvocations
	RegisterContextReadTools        = sessiondapp.RegisterContextReadTools
	RegisterProjectBoardReadTool    = sessiondapp.RegisterProjectBoardReadTool
	RegisterProjectRefreshTool      = sessiondapp.RegisterProjectRefreshTool
	RegisterMemoryTools             = sessiondapp.RegisterMemoryTools
	ScheduledPromptExecutor         = sessiondapp.ScheduledPromptExecutor
	RegisterScheduledTaskCapability = sessiondapp.RegisterScheduledTaskCapability
	RegisterTaskTerminalTools       = sessiondapp.RegisterTaskTerminalTools
	RegisterProductTools            = sessiondapp.RegisterProductTools
	RegisterReviewFilesTool         = sessiondapp.RegisterReviewFilesTool
	RegisterMCPServers              = sessiondapp.RegisterMCPServers
	RegisterMCPLoadTool             = sessiondapp.RegisterMCPLoadTool
	RegisterTimeTool                = sessiondapp.RegisterTimeTool
	RegisterPluginSwitchTools       = sessiondapp.RegisterPluginSwitchTools
	RegisterPluginSelfTools         = sessiondapp.RegisterPluginSelfTools
	ApplyPluginPrompt               = sessiondapp.ApplyPluginPrompt
	RegisterAskApprove              = sessiondapp.RegisterAskApprove
	ProjectBoardSinkFor             = sessiondapp.ProjectBoardSinkFor
	PluginByName                    = sessiondapp.PluginByName
	RegisterGoalTools               = sessiondapp.RegisterGoalTools
	RegisterSkillActivateTool       = sessiondapp.RegisterSkillActivateTool
	WiringFromSpec                  = sessiondapp.WiringFromSpec
)

func initRuntime(storePath string) (*assemble.Runtime, error) {
	return sessiondapp.InitRuntime(storePath)
}

func guardMultiProcess(storePath string) error {
	return sessiondapp.GuardMultiProcess(storePath)
}

var dialHub = sessiondapp.DialHost
