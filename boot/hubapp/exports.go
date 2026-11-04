package hubapp

// InstanceLock is the exported single-instance lock handle.
type InstanceLock = instanceLock

// AcquireInstanceLock exposes the hub's one-instance guard to the supervisor.
func AcquireInstanceLock(stateDir, installID string) (*InstanceLock, error) {
	return acquireInstanceLock(stateDir, installID)
}
