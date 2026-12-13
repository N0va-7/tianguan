// Package intel implements threat-intelligence provider clients, caching and
// deterministic verdict merging. It is a fast path and never invokes an LLM.
package intel

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"tianguan/internal/alert"
)

type Provider interface {
	Name() string
	Lookup(ctx context.Context, ioc alert.IOC) (*Verdict, error)
}

type Verdict struct {
	IOC       alert.IOC       `json:"ioc"`
	Verdict   string          `json:"verdict"`
	Score     float64         `json:"score"`
	Tags      []string        `json:"tags,omitempty"`
	Provider  string          `json:"provider"`
	Raw       json.RawMessage `json:"raw,omitempty"`
	FetchedAt time.Time       `json:"fetched_at"`
	Cached    bool            `json:"cached"`
	RawRef    string          `json:"raw_ref,omitempty"`
	Error     string          `json:"error,omitempty"`
}

type LookupResponse struct {
	IOC     alert.IOC     `json:"ioc"`
	Results []Verdict     `json:"results"`
	Merged  MergedVerdict `json:"merged"`
}

type MergedVerdict struct {
	Verdict string   `json:"verdict"`
	Score   float64  `json:"score"`
	Tags    []string `json:"tags,omitempty"`
}

func Merge(results []Verdict) MergedVerdict {
	merged := MergedVerdict{Verdict: "unknown"}
	if len(results) == 0 {
		return merged
	}
	seenTags := map[string]bool{}
	allBenign := true
	anyUseful := false
	for _, result := range results {
		if result.Error != "" {
			continue
		}
		anyUseful = true
		if result.Verdict != "benign" {
			allBenign = false
		}
		if result.Verdict == "malicious" {
			merged.Verdict = "malicious"
		} else if result.Verdict == "suspicious" && merged.Verdict != "malicious" {
			merged.Verdict = "suspicious"
		}
		if result.Score > merged.Score {
			merged.Score = result.Score
		}
		for _, tag := range result.Tags {
			if !seenTags[tag] {
				seenTags[tag] = true
				merged.Tags = append(merged.Tags, tag)
			}
		}
	}
	if merged.Verdict == "unknown" && anyUseful && allBenign {
		merged.Verdict = "benign"
	}
	sort.Strings(merged.Tags)
	return merged
}
