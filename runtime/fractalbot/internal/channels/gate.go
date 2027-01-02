package channels

import "context"

// GateRequest is a message as its chat platform delivered it, before anything
// has looked at it.
type GateRequest struct {
	// Channel is the name the channel is registered under.
	Channel string
	// Account is the platform's own id of the sender.
	Account string
	// Private is false wherever others can read the message.
	Private bool
	Text    string
}

// GateDecision says whether the message goes on. Reply is shown in the chat;
// empty means silence.
type GateDecision struct {
	Allowed bool
	Reply   string
}

// Gate decides who may use a channel in hosted mode. Where one is set, it
// replaces the allowlists of the configuration, and no approval is taken from
// a chat.
type Gate func(ctx context.Context, request GateRequest) GateDecision

// GateAware is implemented by channels that can be put behind a gate.
type GateAware interface{ SetGate(gate Gate) }

// approveInApp answers an approval button while a gate is set.
const approveInApp = "Approve in the FractalMind App"
