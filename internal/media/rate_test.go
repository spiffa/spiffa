package media

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// timeTable is testdata/time.json, which the page's time.js is pinned to
// as well.
type timeTable struct {
	Frames []struct {
		Rate    Rate
		Frame   int
		Seconds float64
	}
	Labels []struct {
		Rate  Rate
		Label string
	}
	Timecodes []struct {
		Seconds  float64
		Timecode string
	}
}

func readTimeTable(t *testing.T) timeTable {
	t.Helper()
	data, err := os.ReadFile("testdata/time.json")
	if err != nil {
		t.Fatal(err)
	}
	var table timeTable
	if err := json.Unmarshal(data, &table); err != nil {
		t.Fatal(err)
	}
	return table
}

func TestRateStrings(t *testing.T) {
	want := map[Rate]string{{24, 1}: "24", {30000, 1001}: "29.97", {24000, 1001}: "23.976", {60000, 1001}: "59.94"}
	for _, l := range readTimeTable(t).Labels {
		if got := l.Rate.String(); got != l.Label {
			t.Errorf("%v.String() = %q, want %q", l.Rate, got, l.Label)
		}
		if want[l.Rate] == l.Label {
			delete(want, l.Rate)
		}
	}
	if len(want) > 0 {
		t.Errorf("time.json lacks the labels %v", want)
	}
}

func TestRateJSON(t *testing.T) {
	data, err := json.Marshal(Rate{30000, 1001})
	if err != nil || string(data) != "[30000,1001]" {
		t.Fatalf("Marshal = %s, %v; want [30000,1001]", data, err)
	}
	var r Rate
	if err := json.Unmarshal([]byte("[24, 1]"), &r); err != nil || r != (Rate{24, 1}) {
		t.Fatalf("Unmarshal = %v, %v; want {24 1}", r, err)
	}
	if err := json.Unmarshal([]byte(`"24"`), &r); err == nil {
		t.Fatal(`Unmarshal("24") took a string for a rate`)
	}
}

func TestRateFrameAt(t *testing.T) {
	table := readTimeTable(t)
	var big bool
	for _, row := range table.Frames {
		if got := row.Rate.Seconds(row.Frame); math.Abs(got-row.Seconds) > 1e-9 {
			t.Errorf("%v.Seconds(%d) = %v, want %v", row.Rate, row.Frame, got, row.Seconds)
		}
		if got := row.Rate.FrameAt(row.Seconds); got != row.Frame {
			t.Errorf("%v.FrameAt(%v) = %d, want %d", row.Rate, row.Seconds, got, row.Frame)
		}
		big = big || row.Rate == Rate{24, 1} && row.Frame == 89397 && row.Seconds == 3724.875
	}
	if !big {
		t.Error("time.json lacks frame 89397 at 24 fps, 3724.875 s")
	}
	for _, r := range standardRates {
		for n := 0; n <= 1_000_000; n++ {
			if got := r.FrameAt(r.Seconds(n)); got != n {
				t.Fatalf("%v: FrameAt(Seconds(%d)) = %d", r, n, got)
			}
		}
	}
}

func TestTimecode(t *testing.T) {
	for _, row := range readTimeTable(t).Timecodes {
		if got := Timecode(row.Seconds); got != row.Timecode {
			t.Errorf("Timecode(%v) = %q, want %q", row.Seconds, got, row.Timecode)
		}
	}
}
