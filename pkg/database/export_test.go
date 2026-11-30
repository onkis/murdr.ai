package database

// SetBusyTimeoutForTest shortens the wait for the write lock.
func SetBusyTimeoutForTest(ms int) (restore func()) {
	old := busyTimeoutMS
	busyTimeoutMS = ms
	return func() { busyTimeoutMS = old }
}
