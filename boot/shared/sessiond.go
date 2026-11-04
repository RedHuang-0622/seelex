package shared

// Sessiond role, kind and policy vocabulary shared by sessiondapp and hubapp.
const (
	SessiondRoleSession    = "session"
	SessiondRoleSubsession = "subsession"

	SessiondKindSubagent = "subagent"
	SessiondKindTeammate = "teammate"

	ToolsPolicyReadOnly  = "readonly"
	ToolsPolicyReadWrite = "readwrite"
)
