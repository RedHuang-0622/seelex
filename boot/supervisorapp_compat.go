package boot

import "github.com/RedHuang-0622/seelex/boot/supervisorapp"

type SupervisorOptions = supervisorapp.SupervisorOptions
type Supervisor = supervisorapp.Supervisor
type DiagnoseOptions = supervisorapp.DiagnoseOptions
type ShutdownMode = supervisorapp.ShutdownMode

const (
	DefaultCascadeTimeout = supervisorapp.DefaultCascadeTimeout
	ShutdownDrain         = supervisorapp.ShutdownDrain
	ShutdownForce         = supervisorapp.ShutdownForce
)

var (
	ErrNoSessiondBinary  = supervisorapp.ErrNoSessiondBinary
	ErrHostNotRegistered = supervisorapp.ErrHostNotRegistered

	NewSupervisor    = supervisorapp.NewSupervisor
	Diagnose         = supervisorapp.Diagnose
	EnsureSplitBoard = supervisorapp.EnsureSplitBoard
	SplitServe       = supervisorapp.SplitServe
)
