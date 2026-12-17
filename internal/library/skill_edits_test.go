package library

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Joren on Discord: with skills given as copies, an agent's edit of one was
// undone at magpie's next start, the sync making the copy again from the
// library's. The newest edit goes to the library and every other agent
// instead; the library's own change wins when it is newer, and an edit that
// loses is kept with the backups.
func TestSkillCopyEditReachesTheOthers(t *testing.T) {
	h := sandbox(t)
	src := filepath.Join(h, "src/skills")
	skill(t, filepath.Join(src, "pdf"), "pdf", "Read PDFs")
	write(t, filepath.Join(src, "pdf/forms.md"), "forms")
	ok(t)(InstallSkills(src, []string{"pdf"}, []string{"claude", "codex"}))
	ok(t)(SetSkillHow("", HowCopy))
	cl, cx := filepath.Join(h, ".claude/skills/pdf"), filepath.Join(h, ".codex/skills/pdf")
	tick := func() { time.Sleep(20 * time.Millisecond) }

	// Codex edits its copy, a file changed and one taken away
	tick()
	write(t, filepath.Join(cx, "SKILL.md"), "---\nname: pdf\ndescription: Edited in Codex\n---\n")
	if err := os.Remove(filepath.Join(cx, "forms.md")); err != nil {
		t.Fatal(err)
	}
	for range 2 { // a sync, and the one of the next start
		ok(t)(Sync())
		for _, p := range []string{cl, cx, filepath.Join(src, "pdf")} {
			if s := read(t, filepath.Join(p, "SKILL.md")); !strings.Contains(s, "Edited in Codex") {
				t.Fatalf("%s after a sync:\n%s", p, s)
			}
			if _, err := os.Stat(filepath.Join(p, "forms.md")); !os.IsNotExist(err) {
				t.Fatalf("%s still has forms.md: %v", p, err)
			}
		}
		if !ours(cl, "pdf") || !ours(cx, "pdf") || isLink(t, cx) {
			t.Fatal("the copies aren't magpie's any more")
		}
	}
	if !backedUp(t, "Read PDFs") {
		t.Error("the library's skill as it was isn't with the backups")
	}

	// Claude Code edits its copy, then the library's folder is edited by
	// hand after it: the library's wins, Claude Code's is kept aside
	tick()
	write(t, filepath.Join(cl, "SKILL.md"), "---\nname: pdf\ndescription: Edited in Claude\n---\n")
	tick()
	write(t, filepath.Join(src, "pdf/SKILL.md"), "---\nname: pdf\ndescription: Edited by hand\n---\n")
	ok(t)(Sync())
	for _, p := range []string{cl, cx} {
		if s := read(t, filepath.Join(p, "SKILL.md")); !strings.Contains(s, "Edited by hand") {
			t.Fatalf("%s after the library's change:\n%s", p, s)
		}
	}
	if !backedUp(t, "Edited in Claude") {
		t.Error("Claude Code's older edit was lost")
	}

	// both agents edit theirs: the newer one goes everywhere, the other is
	// kept aside
	tick()
	write(t, filepath.Join(cx, "SKILL.md"), "---\nname: pdf\ndescription: Codex again\n---\n")
	tick()
	write(t, filepath.Join(cl, "SKILL.md"), "---\nname: pdf\ndescription: Claude again\n---\n")
	ok(t)(Sync())
	for _, p := range []string{cl, cx, filepath.Join(src, "pdf")} {
		if s := read(t, filepath.Join(p, "SKILL.md")); !strings.Contains(s, "Claude again") {
			t.Fatalf("%s after two edits:\n%s", p, s)
		}
	}
	if !backedUp(t, "Codex again") {
		t.Error("Codex's older edit was lost")
	}

	// a copy only touched, the same bytes, takes nothing
	tick()
	now := time.Now()
	if err := os.Chtimes(filepath.Join(cx, "SKILL.md"), now, now); err != nil {
		t.Fatal(err)
	}
	ok(t)(Sync())
	if s := read(t, filepath.Join(src, "pdf/SKILL.md")); !strings.Contains(s, "Claude again") {
		t.Fatalf("library after a touch:\n%s", s)
	}
}

// backedUp is whether a SKILL.md with text in it is in the backups.
func backedUp(t *testing.T, text string) bool {
	t.Helper()
	found := false
	filepath.WalkDir(BackupDir(), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "SKILL.md" {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), text) {
				found = true
			}
		}
		return nil
	})
	return found
}

func TestSkillCopyMetadataDoesNotRevertLibrary(t *testing.T) {
	for _, file := range []string{"desktop.ini", "Thumbs.db", "docs/.DS_Store", "docs/desktop.ini"} {
		t.Run(file, func(t *testing.T) {
			h := sandbox(t)
			src := filepath.Join(h, "src/skills")
			lib := filepath.Join(src, "pdf")
			skill(t, lib, "pdf", "Original")
			write(t, filepath.Join(lib, "docs/forms.md"), "forms")
			ok(t)(InstallSkills(src, []string{"pdf"}, []string{"claude", "codex"}))
			ok(t)(SetSkillHow("", HowCopy))
			cx := filepath.Join(h, ".codex/skills/pdf")
			paths := []string{lib, cx, filepath.Join(h, ".claude/skills/pdf")}

			// Give the directory a later time than the library edit.
			touch := func(path string) {
				at := time.Now().Add(2 * time.Second)
				if err := os.Chtimes(path, at, at); err != nil {
					t.Fatal(err)
				}
			}
			skill(t, lib, "pdf", "Updated manually")
			meta := filepath.Join(cx, file)
			write(t, meta, "metadata")
			touch(filepath.Dir(meta))
			ok(t)(Sync())
			for _, p := range paths {
				if got := read(t, filepath.Join(p, "SKILL.md")); !strings.Contains(got, "Updated manually") {
					t.Errorf("%s reverted: %q", p, got)
				}
			}

			// A real deletion also changes only the directory time.
			if err := os.Remove(filepath.Join(cx, "docs/forms.md")); err != nil {
				t.Fatal(err)
			}
			touch(filepath.Join(cx, "docs"))
			ok(t)(Sync())
			for _, p := range paths {
				if _, err := os.Stat(filepath.Join(p, "docs/forms.md")); !os.IsNotExist(err) {
					t.Errorf("%s still has forms.md: %v", p, err)
				}
			}
		})
	}
}

// takeEdits must skip realDir resolution on symlinked project skills while
// still marking untouched copies and taking edits from copied project skills.
func TestTakeEditsSkipsSymlinkRealDir(t *testing.T) {
	sandbox(t)
	src := filepath.Join(t.TempDir(), "src")
	write(t, filepath.Join(src, "te-link", "SKILL.md"), "---\nname: te-link\ndescription: link\n---\nbody\n")
	write(t, filepath.Join(src, "te-copy", "SKILL.md"), "---\nname: te-copy\ndescription: copy\n---\nbody\n")
	ok(t)(InstallSkills(src, []string{"te-link", "te-copy"}, nil))

	projLink := filepath.Join(t.TempDir(), "proj-link")
	projCopy := filepath.Join(t.TempDir(), "proj-copy")
	if err := os.MkdirAll(projLink, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projCopy, 0o755); err != nil {
		t.Fatal(err)
	}
	ok(t)(AddProject(projLink))
	ok(t)(ProjectSkill(projLink, "te-link", []string{"claude"}))
	ok(t)(AddProject(projCopy))
	ok(t)(ProjectCopy(projCopy, true))
	ok(t)(ProjectSkill(projCopy, "te-copy", []string{"claude"}))

	linkPath := filepath.Join(projLink, ".claude", "skills", "te-link")
	copyPath := filepath.Join(projCopy, ".claude", "skills", "te-copy")
	wantLink := filepath.Clean(linkPath)
	wantLinkReal := filepath.Join(realDir(filepath.Dir(linkPath)), filepath.Base(linkPath))

	l, err := load()
	if err != nil {
		t.Fatal(err)
	}
	var linkLooks atomic.Int64
	origLook := lookAt
	lookAt = func(p string) (part, bool) {
		c := filepath.Clean(p)
		if c == wantLink || c == wantLinkReal {
			linkLooks.Add(1)
		}
		return origLook(p)
	}
	t.Cleanup(func() { lookAt = origLook })

	res := &Result{}
	l.takeEdits(nil, res)
	if isLink(t, linkPath) && linkLooks.Load() > 0 {
		t.Fatalf("takeEdits called lookAt/realDir %d times on symlinked project skill %s", linkLooks.Load(), linkPath)
	}
	if !l.untouched[copyPath] {
		t.Fatalf("takeEdits did not mark untouched project copy %s", copyPath)
	}

	// Verify an actual edit inside a project copy is still taken into the library.
	// Push mtime forward explicitly so Linux coarse timestamps never fall on the
	// same tick as the copy's mark.
	editedFile := filepath.Join(copyPath, "SKILL.md")
	const wantEdited = "---\nname: te-copy\ndescription: edited\n---\nedited-in-project\n"
	write(t, editedFile, wantEdited)
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(editedFile, later, later); err != nil {
		t.Fatal(err)
	}
	l2, err := load()
	if err != nil {
		t.Fatal(err)
	}
	res2 := &Result{}
	l2.takeEdits(nil, res2)
	if len(res2.Problems) > 0 {
		t.Fatalf("takeEdits problems: %+v", res2.Problems)
	}
	if got := read(t, filepath.Join(skillDir("te-copy"), "SKILL.md")); got != wantEdited {
		t.Fatalf("project copy edit did not propagate to library: %q", got)
	}
}
