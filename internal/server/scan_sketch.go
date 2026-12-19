package server

import "strings"

// Copies of real scan results for the transient progress display only.
type scanSketch struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Detail  string `json:"detail,omitempty"`
	Chapter string `json:"chapter,omitempty"`
	Cached  bool   `json:"cached,omitempty"`
	Done    bool   `json:"done,omitempty"`
}

func (job *novelAssetScanJob) showExtraction(label string, results []*scanExtractWindowResult, cached bool) {
	var batch []scanSketch
	for _, r := range results {
		if r == nil {
			continue
		}
		for _, items := range [][]scanExtractEntity{r.Characters, r.Creatures} {
			for _, x := range items {
				batch = append(batch, scanSketch{Kind: "角色", Name: x.Name, Detail: firstStr(x.Clues, x.RoleTag), Chapter: label, Cached: cached})
			}
		}
		for _, x := range r.Props {
			batch = append(batch, scanSketch{Kind: "道具", Name: x.Name, Detail: x.Clues, Chapter: label, Cached: cached})
		}
		for _, x := range r.Scenes {
			batch = append(batch, scanSketch{Kind: "场景", Name: x.Name, Detail: x.Clues, Chapter: label, Cached: cached})
		}
	}
	job.publishSketches(batch)
}

// Caller holds novelScanMu. Never mutate an older status response's slice.
func (job *novelAssetScanJob) publishSketches(batch []scanSketch) {
	if len(batch) == 0 {
		return
	}
	const limit = 18
	next := make([]scanSketch, 0, limit)
	seen := map[string]bool{}
	for _, items := range [][]scanSketch{batch, job.Sketches} {
		for _, x := range items {
			x.Name = strings.TrimSpace(x.Name)
			key := x.Kind + ":" + x.Name
			if x.Name == "" || seen[key] {
				continue
			}
			seen[key] = true
			x.Detail = makeSnippetLead(x.Detail, 64)
			x.Chapter = makeSnippetLead(x.Chapter, 36)
			next = append(next, x)
			if len(next) == limit {
				break
			}
		}
		if len(next) == limit {
			break
		}
	}
	job.Sketches = next
}
