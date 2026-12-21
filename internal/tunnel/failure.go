package tunnel

// Failure is why a quick tunnel could not be turned on, told to someone who
// knows nothing of tunnels: what happened and what to do, in whole sentences,
// and apart from that the technical line.
type Failure struct {
	Why    string
	Detail string // "" for none
	// Help is the section of docs/remote-access.md, by its anchor, that has a
	// way round, "" for none.
	Help string
}

func (f *Failure) Error() string {
	if f.Detail == "" {
		return f.Why
	}
	return f.Why + " (" + f.Detail + ")"
}

// The sections of docs/remote-access.md that failures name.
const (
	HelpDownload = "when-the-download-is-blocked"
	HelpNetwork  = "when-the-network-blocks-the-tunnel"
	HelpInTheWay = "when-another-program-is-in-the-way"
)

// Offline is the failure of a machine that reaches nothing.
func Offline(detail string) *Failure {
	return &Failure{Why: "This machine seems to be offline. Connect it to the internet and try again.", Detail: detail}
}
