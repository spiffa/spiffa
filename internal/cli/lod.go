package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/lod"
	"github.com/spiffa/spiffa/internal/service"
)

var (
	errLodUsage  = errors.New("usage: spiffa lod ASSET N [--lod KEY=FILE[:NODES][@FROM|%SIZE]... | --lod-json FILE|- | --keep-detected | --clear]")
	errLevelFlag = errors.New("--lod wants KEY=FILE[:NODES][@FROM|%SIZE]")
	// errLevelsKind is the server's words for levels of a version of
	// another kind than model
	errLevelsKind = errors.New("levels are for model versions")
)

// parseLevelFlag is the level --lod KEY=FILE[:NODES][@FROM|%SIZE] gives:
// its key (model or lod:<name>), the role of the .glb it draws, the
// patterns of its nodes, comma-separated (none: the whole file), and where
// it starts, from FROM metres or below SIZE percent of the view.
func parseLevelFlag(s string) (lod.Level, error) {
	key, rest, ok := strings.Cut(s, "=")
	if !ok || !lod.ValidKey(key) {
		return lod.Level{}, errLevelFlag
	}
	l := lod.Level{Key: key}
	if at := strings.LastIndexAny(rest, "@%"); at >= 0 {
		n, err := strconv.ParseFloat(rest[at+1:], 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			return lod.Level{}, errLevelFlag
		}
		if rest[at] == '@' {
			l.From = &n
		} else {
			if n == 0 || n > 100 {
				return lod.Level{}, errLevelFlag
			}
			size := n / 100
			l.Size = &size
		}
		rest = rest[:at]
	}
	// a file's role holds a colon only after lod
	prefix := ""
	if strings.HasPrefix(rest, "lod:") {
		prefix, rest = "lod:", rest[len("lod:"):]
	}
	file, nodes, named := strings.Cut(rest, ":")
	if l.File = prefix + file; !lod.ValidKey(l.File) {
		return lod.Level{}, errLevelFlag
	}
	if named {
		l.Nodes = strings.Split(nodes, ",")
		if slices.Contains(l.Nodes, "") {
			return lod.Level{}, errLevelFlag
		}
	}
	return l, nil
}

// levelsGiven are the levels --lod (one a level) or --lod-json (a JSON
// array of levels in a file, or - for stdin) give, nearest first; nil when
// neither is given.
func (c *command) levelsGiven() ([]lod.Level, error) {
	flags := c.opts.values["lod"]
	from, inJSON := c.value("lod-json")
	if !inJSON {
		var levels []lod.Level
		for _, f := range flags {
			l, err := parseLevelFlag(f)
			if err != nil {
				return nil, err
			}
			levels = append(levels, l)
		}
		return levels, nil
	}
	if len(flags) > 0 {
		return nil, errors.New("give --lod or --lod-json, not both")
	}
	var data []byte
	var err error
	if from == "-" {
		data, err = io.ReadAll(c.stdin)
	} else {
		data, err = os.ReadFile(from)
	}
	if err != nil {
		return nil, fmt.Errorf("--lod-json: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var levels []lod.Level
	if err := dec.Decode(&levels); err != nil {
		return nil, fmt.Errorf("--lod-json: give a JSON array of levels, each {key, label?, file, nodes?, from?, size?}: %w", err)
	}
	if len(levels) == 0 {
		return nil, errors.New("--lod-json: give one level or more")
	}
	return levels, nil
}

// levels prints version N's LOD levels, a line each (service.LevelLine),
// or changes them first: --lod or --lod-json registers levels in their
// place, --keep-detected registers the ones Spiffa detected, --clear
// registers none, so they are detected again. Only the owner and the
// version's author change them. Detection's warnings go to stderr.
func (c *command) levels(ctx context.Context) error {
	args := c.opts.args
	if len(args) != 2 {
		return errLodUsage
	}
	slug := args[0]
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 1 {
		return errLodUsage
	}
	given, err := c.levelsGiven()
	if err != nil {
		return err
	}
	var changes []service.LevelsChange
	if given != nil {
		changes = append(changes, service.LevelsChange{Levels: given})
	}
	if c.has("keep-detected") {
		changes = append(changes, service.LevelsChange{Keep: "detected"})
	}
	if c.has("clear") {
		changes = append(changes, service.LevelsChange{Clear: true})
	}
	if len(changes) > 1 {
		return errLodUsage
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var set api.Levels
	if len(changes) == 1 {
		if err := c.client.Do(ctx, http.MethodPut, assetPath(slug)+"/-/versions/"+strconv.Itoa(n)+"/lod", changes[0], &set); err != nil {
			return err
		}
	} else {
		v, err := c.version(ctx, slug, n)
		if err != nil {
			return err
		}
		if v.LOD == nil {
			return errLevelsKind
		}
		set = *v.LOD
	}
	for _, l := range set.Levels {
		c.println(service.LevelLine(l, set.Source))
	}
	for _, w := range set.Warnings {
		fmt.Fprintln(c.stderr, "warning: "+w)
	}
	return nil
}

// levelKeys sets the keys of capture's --lod: auto or game sets lod, for
// Auto or As in the game; a level of version v, by its key or its name
// (near for model), sets role. A level v lacks is refused, naming v's
// levels.
func levelKeys(keys url.Values, v api.VersionDetail, want string) error {
	if want == "auto" || want == "game" {
		keys.Del("role")
		keys.Set("lod", want)
		return nil
	}
	var levels []api.Level
	if v.LOD != nil {
		levels = v.LOD.Levels
	}
	for _, l := range levels {
		if want == l.Key || strings.EqualFold(want, lod.Name(lod.Level(l))) || (l.Key == "model" && strings.EqualFold(want, "near")) {
			keys.Del("lod")
			keys.Set("role", l.Key)
			return nil
		}
	}
	names := make([]string, len(levels))
	for i, l := range levels {
		names[i] = l.Key
	}
	return fmt.Errorf("no level %s in v%d: %s", want, v.Number, strings.Join(names, ", "))
}
