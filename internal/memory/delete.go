package memory

// RemoveProject deletes the exact installation, owner and repository ID's
// project notes. Organization policies and name-only fixture scopes are never
// deleted as a fallback. Stop new writes for this project before calling it.
func (s *Store) RemoveProject(sc Scope) error {
	if sc.RepositoryID <= 0 {
		return ErrInvalid
	}
	return s.access(sc, func(sh *shard) error {
		// Verify the embedded identity as well as the file name. Refuse to
		// unlink a misdirected backup, nonregular file or damaged document.
		entries, err := sh.read(false)
		if err != nil || entries == nil {
			return err // missing scope is an idempotent success
		}
		name, _ := sh.location(false)
		if sh.root.Remove(name) != nil || sh.dir.Sync() != nil {
			return ErrStorage
		}
		return nil
	})
}
