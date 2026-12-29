package main

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"
	"github.com/gorilla/websocket"
	"github.com/russross/blackfriday/v2"
)

type message struct {
	Title string `json:"title"`
	HTML  string `json:"html"`
	Lines []int  `json:"lines"`
}

func createMessage(html []byte, title string, lines []int) []byte {
	msg := message{
		Title: title,
		HTML:  injectAnchor(html),
		Lines: lines,
	}
	bytes, err := json.Marshal(msg)
	if err != nil {
		logPrintln(err)
		return []byte{}
	}
	return bytes
}

func injectAnchor(html []byte) string {
	var out string
	for i, str := range strings.Split(string(html), "\n") {
		out += fmt.Sprintf("<a id=\"%d\"></a>", i) + str + "\n"
	}
	return out
}

type markupHandler struct {
	initialFileName string
	fw              *fsnotify.Watcher
	mu              sync.Mutex // protects current and subscribers
	subscribers     []*websocket.Conn
	current         []byte
}

// TODO: It should be return err
func newMarkupServer(filename string) *markupHandler {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		logPrintln(err)
		panic(err)
	}
	return &markupHandler{initialFileName: filename, fw: watcher}
}

func (m *markupHandler) Close() error {
	return m.fw.Close()
}

// TODO: It should be return err
func (m *markupHandler) AddFile(filename string) {
	// Watch the directory so that replacing the file does not remove the watch.
	if err := m.fw.Add(filepath.Dir(filename)); err != nil {
		logPrintln(err)
		panic(err)
	}
}

func (m *markupHandler) Start() {
	for {
		select {
		case event, ok := <-m.fw.Events:
			if !ok {
				return
			}
			m.handleEvent(event)
		case err, ok := <-m.fw.Errors:
			if !ok {
				return
			}
			logPrintln("Watch Error:", err)
		}
	}
}

func (m *markupHandler) handleEvent(event fsnotify.Event) {
	if event.Op&(fsnotify.Create|fsnotify.Write) == 0 || filepath.Clean(event.Name) != filepath.Clean(m.initialFileName) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	result, err := markdownFileToHTML(m.initialFileName)
	if err != nil {
		// A later rename may already have removed the file again.
		logPrintln(err)
		return
	}
	lines := diffLines(string(m.current), string(result))
	m.current = result
	msg := createMessage(result, m.initialFileName, lines)
	connected := m.subscribers[:0]
	for _, ws := range m.subscribers {
		if err := ws.WriteMessage(websocket.TextMessage, msg); err != nil {
			logPrintln("WriteMessage Error:", err)
			continue
		}
		connected = append(connected, ws)
	}
	m.subscribers = connected
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
}

func (m *markupHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		if _, ok := err.(websocket.HandshakeError); !ok {
			logPrintln(err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	m.AddFile(m.initialFileName)

	if err := m.subscribe(ws); err != nil {
		logPrintln(err)
		ws.Close()
		return
	}

	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			logPrintln(err)
			break
		}
	}
	ws.Close()
}

func (m *markupHandler) subscribe(ws *websocket.Conn) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	result, err := markdownFileToHTML(m.initialFileName)
	if err != nil {
		return err
	}
	m.current = result
	msg := createMessage(result, m.initialFileName, []int{})
	if err := ws.WriteMessage(websocket.TextMessage, msg); err != nil {
		return err
	}
	m.subscribers = append(m.subscribers, ws)
	return nil
}

func markdownFileToHTML(filename string) ([]byte, error) {
	bytes, err := ioutil.ReadFile(filename)
	if err != nil {
		return nil, err
	}

	return blackfriday.Run(
		bytes,
		blackfriday.WithExtensions(blackfriday.CommonExtensions),
		blackfriday.WithRenderer(newRenderer(blackfriday.HTMLRendererParameters{
			Flags: blackfriday.CommonHTMLFlags,
		})),
	), nil
}
