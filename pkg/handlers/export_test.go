package handlers

import (
	"context"
	"time"
)

// SetAfterRoleLoadForUpdate installs a hook that runs between a permission
// handler's read of the role and its write. It returns a restore func.
func SetAfterRoleLoadForUpdate(f func()) (restore func()) {
	prev := afterRoleLoadForUpdate
	afterRoleLoadForUpdate = f
	return func() { afterRoleLoadForUpdate = prev }
}

// SetSendHTMLEmail replaces the Resend send used for login codes and invites.
// It returns a restore func.
func SetSendHTMLEmail(f func(ctx context.Context, to, subject, html string) error) (restore func()) {
	prev := sendHTMLEmail
	sendHTMLEmail = f
	return func() { sendHTMLEmail = prev }
}

// FinishSandboxSetup exposes finishSandboxSetup to the tests.
var FinishSandboxSetup = finishSandboxSetup

// TerminalStream exposes the terminal relay's view of an attachment.
type TerminalStream = terminalStream

// SetOpenTerminal replaces how the terminal relay reaches a sandbox. It
// returns a restore func.
func SetOpenTerminal(f func(ctx context.Context, sandbox string, cols, rows uint16) (TerminalStream, error)) (restore func()) {
	prev := openTerminal
	openTerminal = f
	return func() { openTerminal = prev }
}

// SetTerminalRecheckInterval changes how often the terminal relay checks that
// its user may still use the agent. It returns a restore func.
func SetTerminalRecheckInterval(d time.Duration) (restore func()) {
	prev := terminalRecheckInterval
	terminalRecheckInterval = d
	return func() { terminalRecheckInterval = prev }
}
