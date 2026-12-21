package assetsfile

import (
	"fmt"
	"regexp"
)

// maxCategory is the longest category, in characters.
const maxCategory = 80

// category is a category path: at most 4 segments joined by '/', each
// lowercase words of letters and digits joined by '-'.
var category = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*(/[a-z0-9]+(-[a-z0-9]+)*){0,3}$`)

// CheckCategory refuses a category an asset cannot have; "" is none and
// passes.
func CheckCategory(c string) error {
	if c == "" || len(c) <= maxCategory && category.MatchString(c) {
		return nil
	}
	return fmt.Errorf("category %q: use lowercase words of letters, digits and '-', joined by '/', at most 4 levels, such as environment/trees", c)
}
