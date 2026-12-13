package templatescmd

import (
	"strings"
	"testing"
)

// Tests for haij#2773: a block inside a Columns or Dynamic content block,
// on a template and on the company layout (haij#2774).

const nestedJSON = `{"id":"` + blockID + `","zone":"body","block_type":"text","position":0,"parent_block_id":"cols1",` +
	`"column_index":1,"content":{},"body_html":{"en":"<p>Hi</p>"},"style":{}}`

func TestTemplatesBlocksInsideAnother(t *testing.T) {
	base := "/api/v1/email_templates/" + tplID + "/blocks"
	srv, log := editFake(t, map[string]answer{
		"POST " + base:                  {201, `{"data":` + nestedJSON + `}`},
		"PATCH " + base + "/" + blockID: {200, `{"data":` + nestedJSON + `}`},
	})
	configHome(t)

	// No --zone: the block takes its parent's.
	exit, out, errOut := run(t, srv, "blocks", "add", tplID, "--type", "text", "--parent-block-id", "cols1", "--column-index=1", "--body-html", "<p>Hi</p>")
	if exit != 0 {
		t.Fatalf("add exit=%d out=%s err=%s", exit, out, errOut)
	}
	b := inner(t, log()[0], "block")
	if b["parent_block_id"] != "cols1" || b["column_index"] != float64(1) || b["block_type"] != "text" {
		t.Errorf("add body = %v", b)
	}
	if _, sent := b["zone"]; sent {
		t.Errorf("zone sent although not given: %v", b)
	}
	if !strings.Contains(out, "inside block cols1") || !strings.Contains(out, "inside:    cols1 (column 1)") {
		t.Errorf("add output:\n%s", out)
	}

	// --top-level sends parent_block_id null, and is a move on its own.
	if exit, out, _ := run(t, srv, "blocks", "move", tplID, blockID, "--top-level", "--json"); exit != 0 || !strings.Contains(out, "out to its zone's top level") {
		t.Fatalf("move out: exit=%d out=%s", exit, out)
	}
	b = inner(t, log()[1], "block")
	if v, sent := b["parent_block_id"]; !sent || v != nil || len(b) != 1 {
		t.Errorf("move out body = %v", b)
	}

	// update moves it into another block's column.
	if exit, _, _ := run(t, srv, "blocks", "update", tplID, blockID, "--parent-block-id", "dyn1", "--column-index", "0", "--json"); exit != 0 {
		t.Fatal("update into a block")
	}
	b = inner(t, log()[2], "block")
	if b["parent_block_id"] != "dyn1" || b["column_index"] != float64(0) || len(b) != 2 {
		t.Errorf("update body = %v", b)
	}

	// Refused before any request.
	n := len(log())
	for _, args := range [][]string{
		{"blocks", "add", tplID, "--type", "text", "--json"},
		{"blocks", "add", tplID, "--zone", "body", "--type", "text", "--top-level", "--json"},
		{"blocks", "add", tplID, "--type", "text", "--parent-block-id", " ", "--json"},
		{"blocks", "update", tplID, blockID, "--parent-block-id", "x", "--top-level", "--json"},
		{"blocks", "move", tplID, blockID, "--top-level", "--column-index", "1", "--json"},
		{"blocks", "move", tplID, blockID, "--column-index", "-1", "--json"},
		{"blocks", "move", tplID, blockID, "--json"},
	} {
		if exit, out, _ := run(t, srv, args...); exit != 2 {
			t.Errorf("%v: exit=%d out=%s", args, exit, out)
		}
	}
	if len(log()) != n {
		t.Errorf("a refused call reached haij: %+v", log()[n:])
	}
}
