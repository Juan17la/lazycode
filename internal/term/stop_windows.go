package term

import "time"

func groupAlive(int) bool { return false }

// stopTree leaves it to Close: closing the pseudo-console ends everything attached to it.
func (t *Tab) stopTree(time.Duration) {}
