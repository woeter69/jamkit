package clock

import "time"

const DiscontinuityThreshold = 250 * time.Millisecond

// Guard compares wall and elapsed progress to detect likely sleep or a clock
// discontinuity. A wall adjustment also invalidates the estimate conservatively.
// It does not discipline either clock or prove host suspend behavior.
type Guard struct {
	initialized   bool
	wall, elapsed int64
}

func (g *Guard) Observe(wall time.Time, elapsed int64) bool {
	currentWall := wall.UnixNano()
	if !g.initialized {
		g.initialized = true
		g.wall = currentWall
		g.elapsed = elapsed
		return false
	}
	wallDelta, wallErr := subtract(currentWall, g.wall)
	elapsedDelta, elapsedErr := subtract(elapsed, g.elapsed)
	g.wall = currentWall
	g.elapsed = elapsed
	if wallErr != nil || elapsedErr != nil || elapsedDelta < 0 {
		return true
	}
	difference, err := subtract(wallDelta, elapsedDelta)
	return err != nil || difference > int64(DiscontinuityThreshold) || difference < -int64(DiscontinuityThreshold)
}
