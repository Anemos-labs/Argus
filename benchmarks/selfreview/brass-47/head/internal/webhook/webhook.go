package webhook

type Job struct {
	// ID is assigned by the service, never by an unsigned delivery header.
	ID           string
	Installation int64
	RepositoryID int64
	Repo         string // owner/name
	Number       int
	// Head is advisory. Workers read the current ref again before running.
	Head      string
	Reason    string
	CommentID int64
}
