package room

import (
	"errors"
	"time"

	"appljamkit/backend/internal/playback"
	"appljamkit/backend/internal/queue"
)

var (
	ErrUnsupportedProvider = errors.New("provider is unavailable for demo playback")
	ErrUnknownDuration     = errors.New("automatic playback requires a known demo duration")
)

// selectPlayback resolves demo metadata by queue entry, so repeated catalog
// tracks remain distinct. Unqueued legacy demo selections have unknown duration.
func selectPlayback(current playback.State, q *queue.State, track, itemID string, auto bool) (playback.State, error) {
	if itemID != "" {
		if track != "" {
			return playback.State{}, ErrInvalidCommand
		}
		item, found := q.Find(itemID)
		if !found {
			return playback.State{}, queue.ErrNotFound
		}
		if item.Provider != "demo" {
			return playback.State{}, ErrUnsupportedProvider
		}
		if auto && item.DurationMillis == 0 {
			return playback.State{}, ErrUnknownDuration
		}
		return playback.State{TrackID: item.TrackID, QueueItemID: item.ID, Provider: item.Provider, Duration: time.Duration(item.DurationMillis) * time.Millisecond, AutoAdvance: auto}, nil
	}
	if auto {
		return playback.State{}, ErrInvalidCommand
	}
	if track != "" {
		return playback.State{TrackID: track, Provider: "demo"}, nil
	}
	if current.TrackID == "" {
		return playback.State{}, ErrInvalidState
	}
	if current.Status == playback.Ended {
		current.Position = 0
		current.QueueItemID = ""
		current.AutoAdvance = false
	}
	return current, nil
}
