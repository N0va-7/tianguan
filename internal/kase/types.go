package kase

import "time"

type Case struct {
	ID        string     `json:"id"`
	DisplayID string     `json:"display_id"`
	Title     string     `json:"title"`
	Severity  string     `json:"severity"`
	Status    string     `json:"status"`
	Summary   string     `json:"summary"`
	Tags      []string   `json:"tags"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
}

type Event struct {
	ID        string         `json:"id"`
	CaseID    string         `json:"case_id"`
	Actor     string         `json:"actor"`
	Action    string         `json:"action"`
	Detail    map[string]any `json:"detail"`
	CreatedAt time.Time      `json:"created_at"`
}

type Link struct {
	CaseID    string         `json:"case_id"`
	Kind      string         `json:"kind"`
	RefID     string         `json:"ref_id"`
	CreatedAt time.Time      `json:"created_at"`
	Summary   map[string]any `json:"summary,omitempty"`
}

type Input struct {
	Title    string   `json:"title"`
	Severity string   `json:"severity,omitempty"`
	Summary  string   `json:"summary,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Links    []Link   `json:"links,omitempty"`
}

type Patch struct {
	Status   *string   `json:"status,omitempty"`
	Severity *string   `json:"severity,omitempty"`
	Summary  *string   `json:"summary,omitempty"`
	Tags     *[]string `json:"tags,omitempty"`
	Title    *string   `json:"title,omitempty"`
}

type Filter struct {
	Status   string
	Severity string
	Query    string
	Limit    int
	Offset   int
}

type Details struct {
	Case  *Case  `json:"case"`
	Links []Link `json:"links"`
}

type TimelineItem struct {
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
	Event     *Event    `json:"event,omitempty"`
	Link      *Link     `json:"link,omitempty"`
}

type Timeline struct {
	Case  *Case          `json:"case"`
	Items []TimelineItem `json:"items"`
}

func displayID(id string) string {
	if len(id) <= 10 {
		return "C-" + id
	}
	return "C-" + id[len(id)-10:]
}
