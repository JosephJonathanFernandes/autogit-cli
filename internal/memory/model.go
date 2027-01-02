package memory

import "time"

// Repository represents a single isolated Git working tree tracked by RepoMemory.
// Each worktree has its own CanonicalPath and therefore its own ID.
type Repository struct {
	ID            int64
	RootPath      string
	CanonicalPath string
	DisplayName   string
	RemoteURL     string
	FirstSeen     time.Time
	LastSeen      time.Time
}

// Session represents a terminal session associated with a repository.
type Session struct {
	ID           string
	RepoID       int64
	Shell        string
	StartedAt    time.Time
	LastActivity time.Time
}

// Command represents a single captured command executed inside a repository.
type Command struct {
	ID         int64
	RepoID     int64
	Command    string
	Cwd        string
	Branch     string
	ExitCode   int
	Timestamp  time.Time
	SessionID  string
	DurationMS int64
	Source     string
}

// Workflow represents a user-defined or discovered sequence of commands in a repository.
type Workflow struct {
	ID          int64
	RepoID      int64
	Name        string
	Description string
	CreatedAt   time.Time
}

// WorkflowCommand links a Command to a Workflow at a specific position.
type WorkflowCommand struct {
	WorkflowID int64
	CommandID  int64
	Position   int
}

// RepoIdentity describes the resolved identity of a Git repository on disk.
type RepoIdentity struct {
	RootPath      string
	CanonicalPath string
	DisplayName   string
	RemoteURL     string
	Branch        string
}

// IngestInput contains the raw metadata for capturing one executed command.
type IngestInput struct {
	Command          string
	Cwd              string
	Branch           string
	ExitCode         int
	Timestamp        time.Time
	SessionID        string
	Shell            string
	DurationMS       int64
	Source           string
	MaxCommandLength int
	Privacy          PrivacyOptions
}

// IngestResult summarizes the outcome of an ingestion call.
type IngestResult struct {
	Repository *Repository
	Command    *Command
	Duplicate  bool
	Truncated  bool
	Excluded   bool
	Redacted   bool
	Reason     string
}

// ListOptions filters repository-scoped command retrieval.
type ListOptions struct {
	Limit       int
	SuccessOnly bool
	FailedOnly  bool
	Branch      string
	SessionID   string
	Since       time.Time
}

// RelocationCandidate reports an existing repository record that shares a
// non-empty remote URL. RepoMemory never auto-merges candidates because
// multiple local clones legitimately share the same remote URL.
type RelocationCandidate struct {
	Repository    Repository
	OldPathExists bool
}
