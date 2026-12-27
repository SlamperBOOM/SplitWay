package session

import "fmt"

// State is a connection session state (data-model.md).
type State string

// States.
const (
	Disconnected State = "Disconnected"
	Connecting   State = "Connecting"
	Connected    State = "Connected"
	Reconnecting State = "Reconnecting"
	Failed       State = "Failed"
)

// Trigger is an event that may move the session to another state.
type Trigger string

// Triggers.
const (
	Connect        Trigger = "connect"
	Ready          Trigger = "ready" // policy filters installed and verification probe passed
	Fail           Trigger = "fail"  // error or timeout while connecting
	ErrorPublished Trigger = "errorPublished"
	Drop           Trigger = "drop" // retryable initial outage, unexpected drop or network change
	AuthRejected   Trigger = "authRejected"
	Cancel         Trigger = "cancel" // user cancels reconnect
	Disconnect     Trigger = "disconnect"
)

var transitions = map[State]map[Trigger]State{
	Disconnected: {Connect: Connecting},
	Connecting:   {Ready: Connected, Fail: Failed, Drop: Reconnecting, Disconnect: Disconnected},
	Failed:       {ErrorPublished: Disconnected},
	Connected:    {Drop: Reconnecting, Disconnect: Disconnected},
	Reconnecting: {Ready: Connected, AuthRejected: Failed, Cancel: Disconnected, Disconnect: Disconnected},
}

// Next returns the state after t, or the unchanged state and an error if t is illegal in s.
func Next(s State, t Trigger) (State, error) {
	if to, ok := transitions[s][t]; ok {
		return to, nil
	}
	return s, fmt.Errorf("session: illegal transition %s --%s-->", s, t)
}
