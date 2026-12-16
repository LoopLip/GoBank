package domain

type Violation struct {
	Invariant string `json:"invariant"`
	ObjectID  string `json:"object_id"`
}

type Reconciliation struct {
	Consistent bool        `json:"consistent"`
	Total      int64       `json:"total_violations"`
	Violations []Violation `json:"violations"`
}
