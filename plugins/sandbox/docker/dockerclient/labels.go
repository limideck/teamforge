package dockerclient

const (
	LabelSessionID = "stella.sandbox.session_id"
	// LabelTeamForgeHome scopes orphan cleanup. It stores a daemon-visible STELLA_HOME
	// path for bind mounts, or "volume:<name>" for named-volume mode.
	LabelTeamForgeHome = "stella.sandbox.stella_home"
	LabelCreatedAt  = "stella.sandbox.created_at" // RFC3339
	LabelOwnerPID   = "stella.sandbox.owner_pid"  // PID of the creating stella process
)
