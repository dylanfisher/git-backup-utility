package lock

// Fd returns the descriptor l holds, so a test can copy it as a forked child would.
func Fd(l *Lock) int { return int(l.f.Fd()) }
