package platform

import "time"

type Project struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Code        string    `json:"code"`
	Description string    `json:"description"`
	Owner       string    `json:"owner"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"createdAt"`
}
type Task struct {
	ID          int64     `json:"id"`
	ProjectID   int64     `json:"projectId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	Priority    string    `json:"priority"`
	Environment string    `json:"environment"`
	CreatedAt   time.Time `json:"createdAt"`
}
type Suite struct {
	ID          int64     `json:"id"`
	ProjectID   int64     `json:"projectId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"createdAt"`
}
type Case struct {
	Alias          string    `json:"alias,omitempty"`
	BearerRef      string    `json:"bearerRef,omitempty"`
	ID             int64     `json:"id"`
	SuiteID        int64     `json:"suiteId"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	Priority       string    `json:"priority"`
	Type           string    `json:"type"`
	Method         string    `json:"method"`
	URL            string    `json:"url"`
	ExpectedStatus int       `json:"expectedStatus"`
	ExpectContains string    `json:"expectContains"`
	Body           string    `json:"body"`
	CreatedAt      time.Time `json:"createdAt"`
}
type Step struct {
	ID          int64     `json:"id"`
	CaseID      int64     `json:"caseId"`
	Order       int       `json:"order"`
	Description string    `json:"description"`
	Expected    string    `json:"expected"`
	CreatedAt   time.Time `json:"createdAt"`
}

// WorkflowMetrics records actual agent execution, not model quality.
type WorkflowMetrics struct {
	PlannerAttempts int    `json:"plannerAttempts"`
	PlannerInvalid  int    `json:"plannerInvalid"`
	PlannerErrors   int    `json:"plannerErrors"`
	Fallback        string `json:"fallback,omitempty"`
	RetryAttempts   int    `json:"retryAttempts"`
	RetryRecovered  int    `json:"retryRecovered"`
	ElapsedMs       int64  `json:"elapsedMs"`
}
type Execution struct {
	Workflow   *WorkflowMetrics `json:"workflow,omitempty"`
	Agent      bool             `json:"agent,omitempty"`
	Summary    string           `json:"summary,omitempty"`
	Results    []CaseResult     `json:"results,omitempty"`
	Skipped    int              `json:"skipped,omitempty"`
	ID         int64            `json:"id"`
	TaskID     int64            `json:"taskId"`
	TaskName   string           `json:"taskName"`
	Status     string           `json:"status"`
	Total      int              `json:"total"`
	Passed     int              `json:"passed"`
	Failed     int              `json:"failed"`
	StartedAt  time.Time        `json:"startedAt"`
	FinishedAt *time.Time       `json:"finishedAt,omitempty"`
}
type Log struct {
	ID          int64     `json:"id"`
	ExecutionID int64     `json:"executionId"`
	Level       string    `json:"level"`
	Message     string    `json:"message"`
	Time        time.Time `json:"time"`
}
type Report struct {
	ID          int64     `json:"id"`
	ExecutionID int64     `json:"executionId"`
	Name        string    `json:"name"`
	Format      string    `json:"format"`
	FileName    string    `json:"fileName"`
	Bytes       int64     `json:"bytes"`
	CreatedAt   time.Time `json:"createdAt"`
}
type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	DisplayName  string    `json:"displayName"`
	Role         string    `json:"role"`
	Salt         string    `json:"salt"`
	PasswordHash string    `json:"passwordHash"`
	CreatedAt    time.Time `json:"createdAt"`
}
type PublicUser struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}

func (u User) Public() PublicUser { return PublicUser{u.ID, u.Username, u.DisplayName, u.Role} }

type Data struct {
	Evaluations []EvalRun   `json:"evaluations,omitempty"`
	Bugs        []Bug       `json:"bugs,omitempty"`
	NextID      int64       `json:"nextId"`
	Projects    []Project   `json:"projects"`
	Tasks       []Task      `json:"tasks"`
	Suites      []Suite     `json:"suites"`
	Cases       []Case      `json:"cases"`
	Steps       []Step      `json:"steps"`
	Executions  []Execution `json:"executions"`
	Logs        []Log       `json:"logs"`
	Reports     []Report    `json:"reports"`
	Users       []User      `json:"users"`
}

func (d *Data) ID() int64 { d.NextID++; return d.NextID }
