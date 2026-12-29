package transport

func WithCheck(c *Cleanup, check func()) { c.check = check }
