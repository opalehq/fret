// Package core holds Fret's domain model: statuses, priorities, parcel numbers.
// Code uses technical English terms; the Fret lexicon only appears in the user interface.
package core

import (
	"fmt"
	"slices"
)

// Status is the state of a file (parcel) in the engine.
// UI wording: docs/reference/statuses.md.
type Status string

const (
	StatusQueued      Status = "queued"      // At the dock
	StatusResolving   Status = "resolving"   // Picked up (or at the forwarder)
	StatusWaiting     Status = "waiting"     // Held at customs
	StatusDownloading Status = "downloading" // In transit
	StatusRetrying    Status = "retrying"    // Missed delivery (retry later)
	StatusPaused      Status = "paused"      // Held at the dock
	StatusVerifying   Status = "verifying"   // Inspection on arrival
	StatusExtracting  Status = "extracting"  // Unpacking
	StatusFinished    Status = "finished"    // Delivered (and unpacked)
	StatusOffline     Status = "offline"     // Return to sender
	StatusCorrupted   Status = "corrupted"   // Damaged parcel
	StatusDuplicate   Status = "duplicate"   // Already in the warehouse
)

// Statuses lists every status, in the order of a parcel's journey.
var Statuses = []Status{
	StatusQueued, StatusResolving, StatusWaiting, StatusDownloading, StatusRetrying, StatusPaused,
	StatusVerifying, StatusExtracting, StatusFinished, StatusOffline, StatusCorrupted, StatusDuplicate,
}

// transitions describes the allowed moves. Any move not listed is refused.
var transitions = map[Status][]Status{
	StatusQueued:      {StatusResolving, StatusPaused, StatusDuplicate},
	StatusResolving:   {StatusDownloading, StatusWaiting, StatusRetrying, StatusOffline, StatusPaused, StatusQueued, StatusDuplicate},
	StatusWaiting:     {StatusResolving, StatusPaused, StatusQueued},
	StatusDownloading: {StatusVerifying, StatusRetrying, StatusOffline, StatusPaused, StatusQueued},
	StatusRetrying:    {StatusQueued, StatusResolving, StatusOffline, StatusPaused},
	StatusPaused:      {StatusQueued, StatusOffline}, // offline: removed from the client that held it
	// Queued, paused: the files of a client could not be stored.
	StatusVerifying:  {StatusExtracting, StatusFinished, StatusCorrupted, StatusDuplicate, StatusQueued, StatusPaused},
	StatusExtracting: {StatusFinished, StatusCorrupted},
	// Terminal states: only a manual resend (back to the queue) is possible, except unpacking a delivered file.
	// Delivered: manual resend, or unpacking once every volume of the archive has arrived.
	StatusFinished:  {StatusQueued, StatusExtracting},
	StatusOffline:   {StatusQueued},
	StatusCorrupted: {StatusQueued},
	StatusDuplicate: {StatusQueued},
}

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	_, ok := transitions[s]
	return ok
}

// CanTransition reports whether moving from s to next is allowed.
func (s Status) CanTransition(next Status) bool {
	return slices.Contains(transitions[s], next)
}

// Terminal reports whether the file has finished its journey (successfully or not).
func (s Status) Terminal() bool {
	switch s {
	case StatusFinished, StatusOffline, StatusCorrupted, StatusDuplicate:
		return true
	}
	return false
}

// Active reports whether the file occupies a dock door.
func (s Status) Active() bool {
	switch s {
	case StatusResolving, StatusWaiting, StatusDownloading:
		return true
	}
	return false
}

// TransitionError reports a forbidden state change.
type TransitionError struct {
	From, To Status
}

func (e *TransitionError) Error() string {
	return fmt.Sprintf("forbidden transition: %s → %s", e.From, e.To)
}

// Transition returns an error if moving from from to to is forbidden.
func Transition(from, to Status) error {
	if !from.Valid() || !to.Valid() || !from.CanTransition(to) {
		return &TransitionError{From: from, To: to}
	}
	return nil
}
