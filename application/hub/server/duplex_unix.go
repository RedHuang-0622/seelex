//go:build !windows

package server

// The platform implementation lives in internal/hubwire. This file remains as
// a build-tag anchor for the thin SplitDuplex forwarding contract in duplex.go.
