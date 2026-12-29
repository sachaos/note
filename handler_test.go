package main

import (
	"bytes"
	"io/ioutil"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

func TestPreviewAfterRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "note.md")
	if err := ioutil.WriteFile(path, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	m := newMarkupServer(path)
	defer m.Close()
	m.AddFile(path)
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-m.fw.Events:
		m.handleEvent(event)
	case <-time.After(3 * time.Second):
		t.Fatal("no rename event")
	}

	m.handleEvent(fsnotify.Event{Name: path, Op: fsnotify.Write})
	m.handleEvent(fsnotify.Event{Name: path + ".bak", Op: fsnotify.Create})
	if m.current != nil {
		t.Fatal("an unrelated file changed the preview")
	}

	if err := ioutil.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(3 * time.Second)
	for {
		select {
		case event := <-m.fw.Events:
			m.handleEvent(event)
			if bytes.Contains(m.current, []byte("replacement")) {
				return
			}
		case <-timeout:
			t.Fatal("preview did not pick up replacement file")
		}
	}
}
