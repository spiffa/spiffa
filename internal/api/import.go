package api

// ImportAsk is what an import request asked for (Request.Import), kept as
// history from when Spiffa imported earlier review tools' data: none is
// filed now. It names the dry run DryRunJob whose run it asked for, which
// found Counts, by key in the order they are shown, and the problems by
// kind, in the order the dry run first met each; Snapshot is the snapshot
// the run took first, its time as <time>. Job is the import job allowing
// it started, "" when it was not allowed.
type ImportAsk struct {
	DryRunJob string               `json:"dryRunJob"`
	Counts    []ImportKeyCount     `json:"counts"`
	Problems  []ImportProblemCount `json:"problems"`
	Snapshot  string               `json:"snapshot"`
	Job       string               `json:"job,omitempty"`
}

// ImportKeyCount is a count of an import request: what its dry run found
// of the key, and of those new.
type ImportKeyCount struct {
	Key   string `json:"key"`
	Found int    `json:"found"`
	New   int    `json:"new"`
}

// ImportProblemCount counts the problems of a kind a dry run met.
type ImportProblemCount struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}
