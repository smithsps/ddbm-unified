package ports

import "time"

// Clock keeps time-dependent policy testable.
type Clock interface{ Now() time.Time }

type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }
