// Command backdate moves the times in a stopped Spiffa's database onto a story's clock, for the README's screenshots
// (tools/screenshots/shoot.mjs): the demo is seeded in a minute, and its pages should read "3 days ago", "yesterday",
// "2 hours ago" rather than "just now" everywhere.
//
//	go run ./tools/screenshots/backdate -db HOME/spiffa.db -map '[["<real>", "<story>"], ...]'
//
// The map pairs moments of the seeding (the real clock) with the times they stand for, both in the store's form
// (store.TimeFormat), the real ones rising. Every time between two pairs is placed in proportion between their story
// times; a time before the first or after the last pair moves as that pair does. Each TEXT column of each table that
// holds a time in the store's form is rewritten, the full-text search's own tables left as they are. Run it only on a
// scratch home, with the server stopped: it refuses a database outside the temp folder (os.TempDir, where the
// harness makes its homes) and one in a user's own Spiffa home.
package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/store"
)

// a time in the store's form, as GLOB matches it
const timeGlob = "[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9].[0-9][0-9][0-9]Z"

func main() {
	db := flag.String("db", "", "the stopped server's spiffa.db")
	pairs := flag.String("map", "", "a JSON list of [real, story] time pairs, the real times rising")
	flag.Parse()
	if *db == "" || *pairs == "" {
		log.Fatal("backdate: give -db and -map")
	}
	var raw [][2]string
	if err := json.Unmarshal([]byte(*pairs), &raw); err != nil || len(raw) == 0 {
		log.Fatalf("backdate: -map: %v", err)
	}
	if err := scratch(*db); err != nil {
		log.Fatalf("backdate: %v", err)
	}
	expr, err := mapping(raw)
	if err != nil {
		log.Fatalf("backdate: %v", err)
	}
	conn, err := sql.Open("sqlite", "file:"+*db)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	n, err := rewrite(conn, expr)
	if err != nil {
		log.Fatalf("backdate: %v", err)
	}
	fmt.Printf("backdate: %d times moved\n", n)
}

// scratch refuses a database that is not a scratch home's: one outside the temp folder, or in the Spiffa home of the
// user (by $HOME, and by the account, which differ under a test wrapper's HOME).
func scratch(db string) error {
	abs, err := filepath.Abs(db)
	if err != nil {
		return err
	}
	real, err := links.Resolve(abs)
	if err != nil {
		return err
	}
	var homes []string
	if h, err := os.UserHomeDir(); err == nil {
		homes = append(homes, h)
	}
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		homes = append(homes, u.HomeDir)
	}
	for _, h := range homes {
		if live, err := links.Resolve(config.DefaultHome(h)); err == nil && files.InRoots(real, []string{live}) {
			return fmt.Errorf("refusing %s: it is in the Spiffa home %s", real, live)
		}
	}
	tmp, err := links.Resolve(os.TempDir())
	if err != nil {
		return err
	}
	if !files.InRoots(real, []string{tmp}) {
		return fmt.Errorf("refusing %s: not under the temp folder %s, where a scratch home is", real, tmp)
	}
	return nil
}

// julian is the Julian day of a time in the store's form, as SQLite's julianday() gives it.
func julian(text string) (float64, error) {
	t, err := time.Parse(store.TimeFormat, text)
	if err != nil {
		return 0, fmt.Errorf("%q is not a time in the form %s", text, store.TimeFormat)
	}
	return float64(t.UnixMilli())/86400000 + 2440587.5, nil
}

// mapping is the SQL expression that moves the time in column %[1]s onto the story's clock, as a Julian day.
func mapping(raw [][2]string) (string, error) {
	type pair struct{ real, story float64 }
	var ps []pair
	for _, r := range raw {
		real, err := julian(r[0])
		if err != nil {
			return "", err
		}
		story, err := julian(r[1])
		if err != nil {
			return "", err
		}
		if len(ps) > 0 && real <= ps[len(ps)-1].real {
			return "", fmt.Errorf("the real times must rise: %s", r[0])
		}
		ps = append(ps, pair{real, story})
	}
	// escaped for Fprintf, so the expression keeps %[1]s for the column
	const jd = "julianday(%%[1]s)"
	var b strings.Builder
	b.WriteString("CASE")
	first := ps[0]
	fmt.Fprintf(&b, " WHEN "+jd+" <= %.10f THEN %.10f + ("+jd+" - %.10f)", first.real, first.story, first.real)
	for i := 1; i < len(ps); i++ {
		a, z := ps[i-1], ps[i]
		fmt.Fprintf(&b, " WHEN "+jd+" <= %.10f THEN %.10f + ("+jd+" - %.10f) * %.10f", z.real, a.story, a.real, (z.story-a.story)/(z.real-a.real))
	}
	last := ps[len(ps)-1]
	fmt.Fprintf(&b, " ELSE %.10f + ("+jd+" - %.10f) END", last.story, last.real)
	return b.String(), nil
}

// rewrite moves every time of every TEXT column of the ordinary tables, and answers how many it moved.
func rewrite(conn *sql.DB, expr string) (int64, error) {
	rows, err := conn.Query(`SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'search%' AND sql NOT LIKE 'CREATE VIRTUAL%'`)
	if err != nil {
		return 0, err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return 0, err
		}
		tables = append(tables, name)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	tx, err := conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var moved int64
	for _, table := range tables {
		cols, err := textColumns(tx, table)
		if err != nil {
			return 0, err
		}
		for _, col := range cols {
			quoted := `"` + col + `"`
			res, err := tx.Exec(fmt.Sprintf(`UPDATE "%s" SET %s = strftime('%%Y-%%m-%%dT%%H:%%M:%%fZ', %s) WHERE %s GLOB '%s'`,
				table, quoted, fmt.Sprintf(expr, quoted), quoted, timeGlob))
			if err != nil {
				return 0, fmt.Errorf("%s.%s: %w", table, col, err)
			}
			n, _ := res.RowsAffected()
			moved += n
		}
	}
	return moved, tx.Commit()
}

// textColumns are a table's columns declared TEXT (generated ones are not listed by table_info).
func textColumns(tx *sql.Tx, table string) ([]string, error) {
	rows, err := tx.Query(fmt.Sprintf(`SELECT name, type FROM pragma_table_info('%s')`, table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			return nil, err
		}
		if strings.EqualFold(typ, "TEXT") {
			cols = append(cols, name)
		}
	}
	return cols, rows.Err()
}
