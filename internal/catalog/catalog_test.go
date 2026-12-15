package catalog

import (
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const schema = `create table Entries (p_cdeKey text, p_cdeType text, p_titles_0_nominal text,
	j_credits text, p_percentFinished real, p_lastAccess integer, p_location text);`

func testDB(t *testing.T, rows string) (sqlite, db string) {
	t.Helper()
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("no sqlite3")
	}
	db = filepath.Join(t.TempDir(), "cc.db")
	cmd := exec.Command(sqlite, db)
	cmd.Stdin = stringsReader(schema + rows)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return sqlite, db
}

func TestLoadCatalog(t *testing.T) {
	credits := `[{"name":{"display":"Austen, Jane","collation":"Austen Jane"},"kind":"Author"},
	{"name":{"display":"Someone Else"},"kind":"Narrator"}]`
	sqlite, db := testDB(t, `
	insert into Entries values ('B0TESTBOOK1','EBOK','Test Book','`+credits+`',39.2849,1794188689,'/mnt/us/documents/x.kfx');
	insert into Entries values ('B0TESTBOOK1','EBOK','Test Book','`+credits+`',null,1791470913,null);
	insert into Entries values ('*abc','PDOC','A scriptlet','[]',0,1794188240,'/mnt/us/documents/a.sh');
	insert into Entries values ('B0TESTBOOK2','EBOK',null,null,null,null,'/mnt/us/documents/y.kfx');
	`)
	books, err := Load(sqlite, db, []string{"B0TESTBOOK1", "*abc", "B0TESTBOOK2", "B0MISSING", "bad'key"})
	if err != nil {
		t.Fatal(err)
	}
	b, ok := books["B0TESTBOOK1"]
	if !ok {
		t.Fatalf("book missing: %v", books)
	}
	if b.Type != "EBOK" || b.Title != "Test Book" || !slices.Equal(b.Authors, []string{"Austen, Jane"}) {
		t.Fatalf("got %+v", b)
	}
	if b.Percent != 39.2849 || !b.LastAccess.Equal(time.Unix(1794188689, 0)) {
		t.Fatalf("percent %v last access %v", b.Percent, b.LastAccess)
	}
	if _, ok := books["*abc"]; !ok {
		t.Fatal("library items are returned too; the caller skips them")
	}
	if b2 := books["B0TESTBOOK2"]; b2.Percent != -1 || b2.Title != "" || len(b2.Authors) != 0 {
		t.Fatalf("empty row: %+v", b2)
	}
	if len(books) != 3 {
		t.Fatalf("got %d books", len(books))
	}
}

func TestLoadNoKeys(t *testing.T) {
	books, err := Load("/nonexistent/sqlite3", "/nonexistent.db", nil)
	if err != nil || len(books) != 0 {
		t.Fatalf("got %v %v", books, err)
	}
}

func TestLoadMissingDB(t *testing.T) {
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("no sqlite3")
	}
	if _, err := Load(sqlite, filepath.Join(t.TempDir(), "none.db"), []string{"B0TESTBOOK1"}); err == nil {
		t.Fatal("no error for a missing catalog")
	}
}
