package modelanchor

import (
	"fmt"
	"regexp"
	"unicode/utf8"

	"github.com/spiffa/spiffa/internal/store"
)

// LineMember is a model in a lineup, a view's line or a lineup file's
// member: the asset and version, the file's role (model, the default, or a
// lod:<name> or variant:<name>), the label its name shows, its position in
// glTF metres, its turn about the up axis in degrees, and its size.
type LineMember struct {
	Asset    string    `json:"asset"`
	Version  int       `json:"version"`
	Role     string    `json:"role"`
	Label    string    `json:"label"`
	Position []float64 `json:"position"`
	Yaw      *float64  `json:"yaw"`
	Scale    *float64  `json:"scale"`
}

// memberRole is the roles a lineup member may show.
var memberRole = regexp.MustCompile(`^(model|(lod|variant):[a-z0-9_-]+)$`)

// Most members a lineup has, and most letters a member's label has.
const (
	MostMembers      = 16
	mostLabelLetters = 60
)

// Check refuses a member whose fields are not a member's: an asset that is
// no slug, a version below 1, another role, a label over 60 letters, a
// position that is not 3 numbers or a size not above 0. It checks the
// fields alone, not that the asset or version exists. Its refusal is a
// store.ErrInvalid that names the field, such as "scale: give a size
// above 0".
func (m LineMember) Check() error {
	var wrong string
	switch {
	case store.CheckSlug(m.Asset) != nil:
		wrong = "asset: give the asset's slug"
	case m.Version < 1:
		wrong = "version: give the version's number, from 1"
	case m.Role != "" && !memberRole.MatchString(m.Role):
		wrong = "role: give model, lod:<name> or variant:<name>"
	case utf8.RuneCountInString(m.Label) > mostLabelLetters:
		wrong = fmt.Sprintf("label: give at most %d letters", mostLabelLetters)
	case m.Position != nil && len(m.Position) != 3:
		wrong = "position: give 3 numbers"
	case m.Scale != nil && *m.Scale <= 0:
		wrong = "scale: give a size above 0"
	default:
		return nil
	}
	return refusal(wrong)
}
