package api

import (
	"net/http"

	"github.com/AutoX/go-server/internal/service"
)

// ======================== 信箱 API ========================

func handleMailboxList(w http.ResponseWriter, r *http.Request) {
	boxes := service.ListMailboxes()
	writeOK(w, map[string]any{"count": len(boxes), "mailboxes": boxes})
}

func handleMailboxBroadcast(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source  string `json:"source"`
		Content string `json:"content"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Content == "" {
		writeError(w, http.StatusBadRequest, "缺少 content")
		return
	}
	source := body.Source
	if source == "" {
		source = "manual"
	}
	count := service.BroadcastToAll(source, body.Content)
	writeOK(w, map[string]any{"message": "已广播", "count": count})
}

func handleMailboxGet(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "缺少 sessionId")
		return
	}
	mb := service.GetMailbox(sessionID)
	if mb == nil {
		writeError(w, http.StatusNotFound, "信箱不存在")
		return
	}
	writeOK(w, mb)
}

func handleMailboxSend(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "缺少 sessionId")
		return
	}
	var body struct {
		Source  string `json:"source"`
		Content string `json:"content"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Content == "" {
		writeError(w, http.StatusBadRequest, "缺少 content")
		return
	}
	source := body.Source
	if source == "" {
		source = "manual"
	}
	if !service.SendToMailbox(sessionID, source, body.Content) {
		writeError(w, http.StatusNotFound, "信箱不存在")
		return
	}
	writeOK(w, map[string]any{"message": "已投递"})
}
