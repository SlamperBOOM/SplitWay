package profile

// LockForBackup excludes ordinary read-modify-write operations until the
// returned function is called. The backup uses a private view of this store
// to avoid recursively acquiring the repository lock.
func (r *Repo) LockForBackup() func() {
	r.mu.Lock()
	return r.mu.Unlock
}
