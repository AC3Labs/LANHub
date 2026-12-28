package main

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0755)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// shared makes a temporary folder the only shared root, so the bin is made
// inside it rather than at the top of the real drive.
func shared(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := allowedRoots
	allowedRoots = []string{dir}
	t.Cleanup(func() { allowedRoots = old })
	return dir
}

func TestTrashMovesRestoresAndNeverOverwrites(t *testing.T) {
	root := shared(t)
	file := filepath.Join(root, "docs", "a.txt")
	write(t, file, "one")
	store, _ := openTrash(filepath.Join(t.TempDir(), "trash.json"))

	item, err := store.Move(file)
	if err != nil {
		t.Fatal(err)
	}
	if exists(file) || read(t, item.Stored) != "one" || !inTrash(item.Stored) {
		t.Fatalf("not moved to the bin: %+v", item)
	}

	write(t, file, "newer")
	if _, err := store.Restore(item.ID); err == nil {
		t.Fatal("restore overwrote a newer file")
	}
	if read(t, file) != "newer" || len(store.List()) != 1 {
		t.Fatal("a refused restore changed something")
	}
	os.Remove(file)
	// The list survives an agent restart.
	again, _ := openTrash(store.file)
	if _, err := again.Restore(item.ID); err != nil {
		t.Fatal(err)
	}
	if read(t, file) != "one" || len(again.List()) != 0 || exists(filepath.Join(root, trashDirName)) {
		t.Fatal("restore didn't put it back and tidy up")
	}
}

func TestTrashFollowsABinInsideADeletedFolder(t *testing.T) {
	root := shared(t)
	folder := filepath.Join(root, "folder")
	write(t, filepath.Join(folder, "inner.txt"), "x")
	store, _ := openTrash(filepath.Join(t.TempDir(), "trash.json"))

	// Put a bin inside folder, as happens when the top can't be written.
	allowedRoots = []string{folder}
	inner, err := store.Move(filepath.Join(folder, "inner.txt"))
	if err != nil {
		t.Fatal(err)
	}
	allowedRoots = []string{root}
	outer, err := store.Move(folder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Restore(outer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Restore(inner.ID); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(folder, "inner.txt")) != "x" {
		t.Fatal("inner file lost")
	}
}

func TestTrashDeletesALinkNotItsTarget(t *testing.T) {
	root := shared(t)
	target := filepath.Join(root, "real.txt")
	write(t, target, "keep")
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("links need permission here")
	}
	store, _ := openTrash(filepath.Join(t.TempDir(), "trash.json"))
	p, _ := resolveEntry(link)
	if _, err := store.Move(p); err != nil {
		t.Fatal(err)
	}
	if exists(link) || read(t, target) != "keep" {
		t.Fatal("the target was touched")
	}
}

func TestTrashRefusesRootsExpiresAndPurges(t *testing.T) {
	root := shared(t)
	store, _ := openTrash(filepath.Join(t.TempDir(), "trash.json"))
	if _, err := store.Move(root); err == nil {
		t.Fatal("deleted the shared folder")
	}
	write(t, filepath.Join(root, "old.txt"), "o")
	item, err := store.Move(filepath.Join(root, "old.txt"))
	if err != nil {
		t.Fatal(err)
	}
	store.expire(-1, time.Now().Add(1000*24*time.Hour))
	store.expire(0, time.Now().Add(29*24*time.Hour))
	if !exists(item.Stored) {
		t.Fatal("expired too soon")
	}
	store.expire(0, time.Now().Add(31*24*time.Hour))
	if exists(item.Stored) || len(store.List()) != 0 {
		t.Fatal("not expired")
	}
}

func TestZipRoundTripAndRefusesToOverwrite(t *testing.T) {
	root := shared(t)
	write(t, filepath.Join(root, "src", "a.txt"), "A")
	write(t, filepath.Join(root, "src", "sub", "b.txt"), "B")
	dest := filepath.Join(root, "out.zip")
	if err := zipCreate([]string{filepath.Join(root, "src")}, dest); err != nil {
		t.Fatal(err)
	}
	if err := zipCreate([]string{filepath.Join(root, "src")}, dest); err == nil {
		t.Fatal("overwrote a zip")
	}
	z, _, err := openZip(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if top := zipList(z.File, ""); len(top) != 1 || top[0].Name != "src" || top[0].Type != "dir" {
		t.Fatalf("top: %+v", top)
	}
	if in := zipList(z.File, "src"); len(in) != 2 || in[0].Name != "sub" || in[1].Name != "a.txt" {
		t.Fatalf("src: %+v", in)
	}
	out := filepath.Join(root, "unzipped")
	if _, err := zipExtract(z.File, []string{"src/sub"}, "src", out); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(out, "sub", "b.txt")) != "B" || exists(filepath.Join(out, "a.txt")) {
		t.Fatal("wrong selection extracted")
	}
	write(t, filepath.Join(out, "a.txt"), "mine")
	if _, err := zipExtract(z.File, nil, "src", out); err == nil || read(t, filepath.Join(out, "a.txt")) != "mine" {
		t.Fatal("overwrote on extract")
	}
}

func TestZipEntriesCannotEscapeTheFolder(t *testing.T) {
	root := shared(t)
	bad := filepath.Join(root, "bad.zip")
	f, _ := os.Create(bad)
	w := zip.NewWriter(f)
	for _, n := range []string{"../escape.txt", "/abs.txt", `..\win.txt`, "ok.txt"} {
		e, _ := w.Create(n)
		e.Write([]byte("x"))
	}
	w.Close()
	f.Close()
	z, _, err := openZip(bad)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	n, err := zipExtract(z.File, nil, "", filepath.Join(root, "in"))
	if err != nil || n != 1 || exists(filepath.Join(root, "escape.txt")) || exists(filepath.Join(root, "win.txt")) {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestIndexFindsShallowFirstAndDropsDeleted(t *testing.T) {
	root := shared(t)
	write(t, filepath.Join(root, "a", "deep", "Report.txt"), "1")
	write(t, filepath.Join(root, "report-top.txt"), "2")
	write(t, filepath.Join(root, trashDirName, "x", "report.bak"), "3")
	ix := buildIndex([]string{root}, 100)
	got, truncated := ix.search(root, "report", 10)
	if truncated || len(got) != 2 || got[0].Name != "report-top.txt" {
		t.Fatalf("%v %+v", truncated, got)
	}
	os.Remove(filepath.Join(root, "report-top.txt"))
	if got, _ := ix.search(root, "report", 10); len(got) != 1 {
		t.Fatalf("deleted file still listed: %+v", got)
	}
	if got, _ := ix.search(filepath.Join(root, "a"), "report", 10); len(got) != 1 {
		t.Fatal("folder filter")
	}
	if small := buildIndex([]string{root}, 1); !small.partial {
		t.Fatal("limit not reported")
	}
}

func TestTrashIgnoresABinThatIsReallyALink(t *testing.T) {
	root := shared(t)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(root, trashDirName)); err != nil {
		t.Skip("links need permission here")
	}
	write(t, filepath.Join(root, "f.txt"), "x")
	store, _ := openTrash(filepath.Join(t.TempDir(), "trash.json"))
	if _, err := store.Move(filepath.Join(root, "f.txt")); err == nil {
		t.Fatal("used a planted bin")
	}
	if read(t, filepath.Join(root, "f.txt")) != "x" {
		t.Fatal("file lost")
	}
}

func TestThumbIsSmallAndTurnedTheRightWay(t *testing.T) {
	root := shared(t)
	img := image.NewRGBA(image.Rect(0, 0, 800, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 400; x++ {
			img.Set(x, y, color.RGBA{255, 0, 0, 255}) // left half red
		}
	}
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, img, nil); err != nil {
		t.Fatal(err)
	}
	// An EXIF block saying "turn a quarter clockwise", as phones write.
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0, 0, 0, 0, 0}
	app1 := append([]byte("Exif\x00\x00"), tiff...)
	turned := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0, byte(len(app1) + 2)}, app1...)
	turned = append(turned, plain.Bytes()[2:]...)
	p := filepath.Join(root, "phone.jpg")
	os.WriteFile(p, turned, 0644)

	b, err := makeThumb(p)
	if err != nil {
		t.Fatal(err)
	}
	out, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if out.Bounds().Dx() != 96 || out.Bounds().Dy() != 192 {
		t.Fatalf("size %v", out.Bounds())
	}
	top, _, _, _ := out.At(48, 20).RGBA()
	_, bottomG, _, _ := out.At(48, 170).RGBA()
	if top>>8 < 200 || bottomG>>8 > 60 {
		t.Fatalf("not turned: top %d bottom %d", top>>8, bottomG>>8)
	}
	write(t, filepath.Join(root, "no.jpg"), "not a picture")
	if _, err := makeThumb(filepath.Join(root, "no.jpg")); err == nil {
		t.Fatal("made a thumbnail of text")
	}
}

func TestScanTotalsFoldersAndListsBigFiles(t *testing.T) {
	root := shared(t)
	write(t, filepath.Join(root, "a", "big.bin"), strings.Repeat("x", 5000))
	write(t, filepath.Join(root, "a", "b", "mid.bin"), strings.Repeat("y", 3000))
	write(t, filepath.Join(root, "small.txt"), "s")
	write(t, filepath.Join(root, trashDirName, "old", "junk"), strings.Repeat("z", 9000))
	os.Link(filepath.Join(root, "a", "big.bin"), filepath.Join(root, "a", "again.bin"))
	j, err := scans.start(root, 2000)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		j.mu.Lock()
		done := j.status == "done"
		j.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, err := j.usage(root)
	if err != nil || len(got) != 2 || got[0].Name != "a" {
		t.Fatalf("%v %+v", err, got)
	}
	wantSize := int64(8000)
	if runtime.GOOS == "windows" {
		wantSize = 13000 // the second name of big.bin counts there
	}
	if got[0].Size != wantSize {
		t.Fatalf("folder size %d, want %d", got[0].Size, wantSize)
	}
	for _, f := range j.files {
		if f.Size < 2000 || inTrash(f.Path) {
			t.Fatalf("listed %+v", f)
		}
	}
	if _, err := j.usage(filepath.Dir(root)); err == nil {
		t.Fatal("looked outside the scan")
	}
}

func TestQuickHashSeesTheEndOfAFile(t *testing.T) {
	root := shared(t)
	same := strings.Repeat("a", 200_000)
	write(t, filepath.Join(root, "1"), same+"1")
	write(t, filepath.Join(root, "2"), same+"2")
	write(t, filepath.Join(root, "3"), same+"1")
	h := func(n string) string { s, _ := quickHash(filepath.Join(root, n)); return s }
	if h("1") == h("2") || h("1") != h("3") {
		t.Fatal("quick hash")
	}
}
