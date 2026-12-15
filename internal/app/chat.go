package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/montagoc/aylmeri/internal/chat"
	"github.com/montagoc/aylmeri/internal/config"
	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/render"
)

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// liveChat is a conversation with an answer being written.
type liveChat struct {
	conv   *chat.Conversation
	cancel context.CancelFunc
	msg    int // index of the assistant message being written
	dirty  bool
	done   chan struct{}
}

// AttachmentView is an attachment without its content.
type AttachmentView struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

func viewAttachment(a chat.Attachment) AttachmentView {
	return AttachmentView{ID: a.ID, Kind: a.Kind, Name: a.Name, Size: a.Size, SHA256: a.SHA256, Ref: a.Ref, Truncated: a.Truncated}
}

// AnswerView is one answer, parsed for display.
type AnswerView struct {
	Content    string          `json:"content"` // the source, for copying
	Tree       render.Node     `json:"tree"`
	Thinking   string          `json:"thinking,omitempty"`
	Model      string          `json:"model"`
	Connection string          `json:"connection"`
	Location   string          `json:"location"`
	Stats      *chat.Stats     `json:"stats,omitempty"`
	State      string          `json:"state,omitempty"`
	Problem    *ollama.Problem `json:"problem,omitempty"`
	Created    time.Time       `json:"created"`
}

// MessageView is one turn as the interface shows it.
type MessageView struct {
	ID          string           `json:"id"`
	Role        string           `json:"role"`
	Content     string           `json:"content,omitempty"`
	Attachments []AttachmentView `json:"attachments,omitempty"`
	Answer      *AnswerView      `json:"answer,omitempty"`
	Answers     int              `json:"answers,omitempty"`
	Current     int              `json:"current"`
	TaskID      string           `json:"task_id,omitempty"`
	Task        any              `json:"task,omitempty"`
	Created     time.Time        `json:"created"`
}

// ConversationView is a conversation as the interface shows it.
type ConversationView struct {
	ID         string               `json:"id"`
	Title      string               `json:"title"`
	Created    time.Time            `json:"created"`
	Updated    time.Time            `json:"updated"`
	Model      string               `json:"model"`
	Connection string               `json:"connection"`
	Scope      string               `json:"scope,omitempty"`
	Overrides  config.ModelSettings `json:"overrides"`
	Consent    *chat.Consent        `json:"cloud_consent,omitempty"`
	Messages   []MessageView        `json:"messages"`
	Streaming  bool                 `json:"streaming"`
}

func (a *App) viewMessage(m *chat.Message) MessageView {
	v := MessageView{ID: m.ID, Role: m.Role, Content: m.Content, Current: m.Current, TaskID: m.TaskID, Created: m.Created}
	for _, at := range m.Attachments {
		v.Attachments = append(v.Attachments, viewAttachment(at))
	}
	if ans := m.Answer(); ans != nil {
		v.Answers, v.Current = len(m.Answers), m.Current
		v.Answer = &AnswerView{Content: ans.Content, Tree: render.Markdown(ans.Content), Thinking: ans.Thinking,
			Model: ans.Model, Connection: ans.Connection, Location: ans.Location, Stats: ans.Stats,
			State: ans.State, Problem: ans.Problem, Created: ans.Created}
	}
	if m.Role == "task" && m.TaskID != "" {
		v.Task = a.taskView(m.TaskID)
	}
	return v
}

func (a *App) viewConversation(c *chat.Conversation) *ConversationView {
	v := &ConversationView{ID: c.ID, Title: c.Title, Created: c.Created, Updated: c.Updated, Model: c.Model,
		Connection: c.Connection, Scope: c.Scope, Overrides: c.Overrides, Consent: c.Consent, Messages: []MessageView{}}
	for i := range c.Messages {
		v.Messages = append(v.Messages, a.viewMessage(&c.Messages[i]))
	}
	_, v.Streaming = a.live[c.ID]
	return v
}

// load returns the conversation being written if there is one, else the
// saved copy. The caller holds chatMu.
func (a *App) load(id string) (*chat.Conversation, error) {
	if lc, ok := a.live[id]; ok {
		return lc.conv, nil
	}
	return a.chats.Get(id)
}

// recoverInterrupted marks answers that were being written when the
// application last stopped, so they are shown as incomplete, not lost.
func (a *App) recoverInterrupted() {
	for _, s := range a.chats.List() {
		c, err := a.chats.Get(s.ID)
		if err != nil {
			continue
		}
		changed := false
		for i := range c.Messages {
			for j := range c.Messages[i].Answers {
				ans := &c.Messages[i].Answers[j]
				if ans.State == chat.StateStreaming {
					ans.State, changed = chat.StatePartial, true
					if ans.Content == "" {
						ans.State = chat.StateError
						ans.Problem = &ollama.Problem{Title: "This answer was interrupted",
							Detail: "Aylmeri closed before the model answered.", Fix: "Ask again to get an answer."}
					}
				}
			}
		}
		if changed {
			_ = a.chats.Save(c)
		}
	}
}

// Conversations lists saved conversations, filtered by a search.
func (a *App) Conversations(query string) []chat.Summary {
	out := a.chats.Search(query)
	if out == nil {
		out = []chat.Summary{}
	}
	return out
}

// Conversation returns one conversation.
func (a *App) Conversation(id string) (*ConversationView, error) {
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	c, err := a.load(id)
	if err != nil {
		return nil, err
	}
	return a.viewConversation(c), nil
}

// mutate changes a conversation and saves it.
func (a *App) mutate(id string, change func(c *chat.Conversation) error) (*ConversationView, error) {
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	c, err := a.load(id)
	if err != nil {
		return nil, err
	}
	if err := change(c); err != nil {
		return nil, err
	}
	if err := a.chats.Save(c); err != nil {
		return nil, err
	}
	a.emit("chat.list", nil)
	return a.viewConversation(c), nil
}

// RenameConversation sets a title the application will not replace.
func (a *App) RenameConversation(id, title string) (*ConversationView, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return nil, fmt.Errorf("a title cannot be empty")
	}
	if utf8.RuneCountInString(title) > 120 {
		title = string([]rune(title)[:120])
	}
	return a.mutate(id, func(c *chat.Conversation) error {
		c.Title, c.TitleEdited = title, true
		return nil
	})
}

// SetConversationModel switches the model later answers come from.
func (a *App) SetConversationModel(id, connection, model string) (*ConversationView, error) {
	return a.mutate(id, func(c *chat.Conversation) error {
		c.Model, c.Connection = model, connection
		return nil
	})
}

// SetConversationOverrides changes inference settings for one conversation.
func (a *App) SetConversationOverrides(id string, s config.ModelSettings) (*ConversationView, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return a.mutate(id, func(c *chat.Conversation) error {
		c.Overrides = s
		return nil
	})
}

// SetConversationScope picks the saved scope tasks in this conversation use.
func (a *App) SetConversationScope(id, scopeName string) (*ConversationView, error) {
	return a.mutate(id, func(c *chat.Conversation) error {
		c.Scope = scopeName
		return nil
	})
}

// WithdrawConsent takes back the permission to send attached material
// in this conversation to a cloud model.
func (a *App) WithdrawConsent(id string) (*ConversationView, error) {
	return a.mutate(id, func(c *chat.Conversation) error {
		c.Consent = nil
		return nil
	})
}

// DeleteConversation stops any answer in flight and removes the conversation.
func (a *App) DeleteConversation(id string) error {
	a.StopAnswer(id, true)
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	if err := a.chats.Delete(id); err != nil {
		return err
	}
	a.emit("chat.list", nil)
	return nil
}

// DeleteAllConversations removes every conversation and says how many.
func (a *App) DeleteAllConversations() (int, error) {
	n := 0
	for _, s := range a.chats.List() {
		if err := a.DeleteConversation(s.ID); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ExportConversation returns a conversation as a file to save.
func (a *App) ExportConversation(id, format string) (name string, data []byte, err error) {
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	c, err := a.load(id)
	if err != nil {
		return "", nil, err
	}
	base := safeFileName(c.Title)
	switch format {
	case "json":
		data, err = json.MarshalIndent(c, "", "  ")
		return base + ".json", data, err
	case "md", "":
		return base + ".md", []byte(c.Markdown()), nil
	}
	return "", nil, fmt.Errorf("unknown export format %q", format)
}

func safeFileName(title string) string {
	var b strings.Builder
	for _, r := range title {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteRune('-')
		}
		if b.Len() >= 60 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "aylmeri-export"
	}
	return out
}

// Limits on what can be attached to a message.
const (
	maxAttachText  = 256 << 10 // of text given to the model, per attachment
	maxAttachImage = 8 << 20
	maxAttachFile  = 64 << 20 // larger files are refused outright
	maxStaged      = 16
)

func (a *App) stage(at chat.Attachment) (AttachmentView, error) {
	a.stageMu.Lock()
	defer a.stageMu.Unlock()
	if len(a.staged) >= maxStaged {
		return AttachmentView{}, fmt.Errorf("at most %d things can be attached to one message", maxStaged)
	}
	at.ID = "a" + newID()
	a.staged[at.ID] = at
	return viewAttachment(at), nil
}

// Unstage drops an attachment that has not been sent.
func (a *App) Unstage(id string) {
	a.stageMu.Lock()
	delete(a.staged, id)
	a.stageMu.Unlock()
}

// clipText bounds text given to a model, cutting at a line where it can.
func clipText(text string, max int) (string, bool) {
	if len(text) <= max {
		return text, false
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	if i := strings.LastIndexByte(text[:cut], '\n'); i > max*3/4 {
		cut = i
	}
	return text[:cut], true
}

// AttachFiles reads files from disk so they can be sent with the next
// message. Text files are sent as text, images as images. Anything else
// is refused with an explanation. The files themselves are not changed.
func (a *App) AttachFiles(paths []string) (views []AttachmentView, problems []string) {
	views = []AttachmentView{}
	for _, path := range paths {
		at, err := readAttachment(path)
		if err != nil {
			problems = append(problems, filepath.Base(path)+": "+err.Error())
			continue
		}
		v, err := a.stage(at)
		if err != nil {
			problems = append(problems, err.Error())
			break
		}
		views = append(views, v)
	}
	return views, problems
}

func readAttachment(path string) (chat.Attachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		return chat.Attachment{}, fmt.Errorf("it could not be opened")
	}
	if !info.Mode().IsRegular() {
		return chat.Attachment{}, fmt.Errorf("it is not a regular file")
	}
	if info.Size() > maxAttachFile {
		return chat.Attachment{}, fmt.Errorf("it is larger than 64 MB; import it as evidence instead")
	}
	f, err := os.Open(path)
	if err != nil {
		return chat.Attachment{}, fmt.Errorf("it could not be opened")
	}
	defer f.Close()
	h := sha256.New()
	head := make([]byte, maxAttachImage+1)
	n, _ := io.ReadFull(io.TeeReader(f, h), head)
	head = head[:n]
	if _, err := io.Copy(h, f); err != nil {
		return chat.Attachment{}, fmt.Errorf("it could not be read")
	}
	at := chat.Attachment{Name: filepath.Base(path), Size: info.Size(), SHA256: hex.EncodeToString(h.Sum(nil))}
	switch http.DetectContentType(head) {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		if info.Size() > maxAttachImage {
			return at, fmt.Errorf("images are limited to 8 MB")
		}
		at.Kind, at.Image = chat.KindImage, base64.StdEncoding.EncodeToString(head)
		return at, nil
	}
	text := head
	if len(text) > maxAttachText+4 {
		text = text[:maxAttachText+4]
	}
	probe := text
	for len(probe) > 0 && len(probe) > len(text)-4 && !utf8.Valid(probe) {
		probe = probe[:len(probe)-1] // a multi-byte character cut at the end is fine
	}
	if !utf8.Valid(probe) || strings.IndexByte(string(probe), 0) >= 0 {
		return at, fmt.Errorf("it is not a text file or an image. Import it in Evidence to keep it with its hash")
	}
	at.Kind = chat.KindFile
	at.Text, at.Truncated = clipText(string(probe), maxAttachText)
	if int64(len(probe)) < info.Size() {
		at.Truncated = true
	}
	return at, nil
}

// SendRequest is a message from the user.
type SendRequest struct {
	Conversation string   `json:"conversation"` // empty starts a new one
	Model        string   `json:"model"`        // optional: switch to this model first
	Connection   string   `json:"connection"`
	Text         string   `json:"text"`
	Attachments  []string `json:"attachments"` // ids of staged attachments
	// Consent is true when the user has just agreed, in the dialog, to
	// send this conversation's attached material to a cloud model.
	Consent bool `json:"consent"`
}

// SendResult is either the updated conversation with an answer on its
// way, or a request for consent with nothing sent and nothing changed.
type SendResult struct {
	Conversation *ConversationView     `json:"conversation,omitempty"`
	NeedConsent  *chat.ConsentRequired `json:"need_consent,omitempty"`
}

var errBusy = errors.New("wait for the current answer, or stop it first")

// Send adds the user's message and starts the model's answer.
func (a *App) Send(req SendRequest) (SendResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" && len(req.Attachments) == 0 {
		return SendResult{}, fmt.Errorf("write a message first")
	}
	if len(text) > 1<<20 {
		return SendResult{}, fmt.Errorf("that message is too long; attach it as a file instead")
	}
	// Which model, and where does it run?
	model, conn := req.Model, req.Connection
	if req.Conversation != "" && model == "" {
		a.chatMu.Lock()
		c, err := a.load(req.Conversation)
		a.chatMu.Unlock()
		if err != nil {
			return SendResult{}, err
		}
		model, conn = c.Model, c.Connection
	}
	prefs := a.prefs.Get()
	if model == "" {
		model = prefs.DefaultModel
	}
	if conn == "" {
		conn = prefs.ActiveConnection
	}
	if model == "" {
		return SendResult{}, &ProblemError{ollama.Problem{Title: "Choose a model first",
			Detail: "No model is selected for this conversation.", Fix: "Pick one from the model list at the top of the window."}}
	}
	info, client, err := a.findModel(a.ctx, conn, model)
	if err != nil {
		return SendResult{}, err
	}
	if err := a.allowed(info, prefs); err != nil {
		return SendResult{}, err
	}

	a.stageMu.Lock()
	var attachments []chat.Attachment
	for _, id := range req.Attachments {
		at, ok := a.staged[id]
		if !ok {
			a.stageMu.Unlock()
			return SendResult{}, fmt.Errorf("an attachment is no longer available; attach it again")
		}
		attachments = append(attachments, at)
	}
	a.stageMu.Unlock()
	for _, at := range attachments {
		if at.Kind == chat.KindImage && !info.Vision {
			return SendResult{}, &ProblemError{ollama.Problem{Title: "This model cannot read images",
				Detail: fmt.Sprintf("%s does not list the vision capability, so %s cannot be sent to it.", info.Name, at.Name),
				Fix:    "Remove the image, or switch to a model marked “vision”."}}
		}
	}

	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	var c *chat.Conversation
	if req.Conversation == "" {
		c = a.chats.Create(info.Name, info.Connection)
	} else {
		if _, busy := a.live[req.Conversation]; busy {
			return SendResult{}, errBusy
		}
		if c, err = a.chats.Get(req.Conversation); err != nil {
			return SendResult{}, err
		}
	}
	c.Model, c.Connection = info.Name, info.Connection
	now := time.Now().UTC()
	user := chat.Message{ID: "m" + newID(), Role: "user", Content: text, Attachments: attachments, Created: now}
	c.Messages = append(c.Messages, user)
	at := len(c.Messages) - 1

	// The consent rule. Nothing has been saved or sent yet.
	if err := c.CheckConsent(info.Location, info.Name, at); err != nil {
		var need *chat.ConsentRequired
		if errors.As(err, &need) && !req.Consent {
			return SendResult{NeedConsent: need}, nil
		}
		c.Consent = &chat.Consent{At: now, Model: info.Name}
	}
	if !c.TitleEdited && at == 0 {
		title := text
		if title == "" && len(attachments) > 0 {
			title = attachments[0].Name
		}
		c.Title = chat.TitleFrom(title)
	}
	c.Messages = append(c.Messages, chat.Message{ID: "m" + newID(), Role: "assistant", Created: now,
		Answers: []chat.Answer{{Model: info.Name, Connection: info.Connection, Location: info.Location,
			State: chat.StateStreaming, Created: now}}})
	if err := a.chats.Save(c); err != nil {
		return SendResult{}, err
	}
	a.stageMu.Lock()
	for _, id := range req.Attachments {
		delete(a.staged, id)
	}
	a.stageMu.Unlock()
	a.start(c, len(c.Messages)-1, client, info, at == 0)
	a.emit("chat.list", nil)
	return SendResult{Conversation: a.viewConversation(c)}, nil
}

// allowed applies the rules that do not depend on the conversation.
func (a *App) allowed(info ModelInfo, prefs config.Preferences) error {
	if !info.Chat {
		return &ProblemError{ollama.Problem{Title: "This model cannot chat",
			Detail: info.Name + " only produces embeddings.", Fix: "Pick a different model."}}
	}
	if info.Location == ollama.LocationCloud && !prefs.AllowCloud {
		return &ProblemError{ollama.Problem{Title: "Cloud models are turned off",
			Detail: info.Name + " runs on Ollama's cloud, and this computer is set to keep everything local.",
			Fix:    "Pick a model that runs on this computer, or turn cloud models on in Settings, Privacy and Storage."}}
	}
	return nil
}

// Regenerate asks for another answer to the last message. The earlier
// answer is kept and can be shown again. model may name a different
// model to answer with; empty keeps the conversation's.
func (a *App) Regenerate(id, connection, model string, consent bool) (SendResult, error) {
	a.chatMu.Lock()
	c, err := a.load(id)
	if err != nil {
		a.chatMu.Unlock()
		return SendResult{}, err
	}
	if _, busy := a.live[id]; busy {
		a.chatMu.Unlock()
		return SendResult{}, errBusy
	}
	if model == "" {
		model, connection = c.Model, c.Connection
	}
	a.chatMu.Unlock()

	info, client, err := a.findModel(a.ctx, connection, model)
	if err != nil {
		return SendResult{}, err
	}
	if err := a.allowed(info, a.prefs.Get()); err != nil {
		return SendResult{}, err
	}
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	if _, busy := a.live[id]; busy {
		return SendResult{}, errBusy
	}
	if c, err = a.chats.Get(id); err != nil {
		return SendResult{}, err
	}
	last := len(c.Messages) - 1
	if last < 1 || c.Messages[last].Role != "assistant" {
		return SendResult{}, fmt.Errorf("there is no answer to replace")
	}
	now := time.Now().UTC()
	if err := c.CheckConsent(info.Location, info.Name, last-1); err != nil {
		var need *chat.ConsentRequired
		if errors.As(err, &need) && !consent {
			return SendResult{NeedConsent: need}, nil
		}
		c.Consent = &chat.Consent{At: now, Model: info.Name}
	}
	for _, m := range c.Messages[:last] {
		for _, at := range m.Attachments {
			if at.Kind == chat.KindImage && !info.Vision {
				return SendResult{}, &ProblemError{ollama.Problem{Title: "This model cannot read images",
					Detail: info.Name + " does not list the vision capability, and this conversation contains an image.",
					Fix:    "Switch to a model marked “vision”."}}
			}
		}
	}
	c.Model, c.Connection = info.Name, info.Connection
	msg := &c.Messages[last]
	msg.Answers = append(msg.Answers, chat.Answer{Model: info.Name, Connection: info.Connection,
		Location: info.Location, State: chat.StateStreaming, Created: now})
	msg.Current = len(msg.Answers) - 1
	if err := a.chats.Save(c); err != nil {
		return SendResult{}, err
	}
	a.start(c, last, client, info, false)
	return SendResult{Conversation: a.viewConversation(c)}, nil
}

// ShowAnswer switches which of a message's answers is shown and used as
// history for later turns.
func (a *App) ShowAnswer(id, messageID string, index int) (*ConversationView, error) {
	a.chatMu.Lock()
	_, busy := a.live[id]
	a.chatMu.Unlock()
	if busy {
		return nil, errBusy
	}
	return a.mutate(id, func(c *chat.Conversation) error {
		for i := range c.Messages {
			if m := &c.Messages[i]; m.ID == messageID && index >= 0 && index < len(m.Answers) {
				m.Current = index
				return nil
			}
		}
		return fmt.Errorf("that answer no longer exists")
	})
}

// StopAnswer stops the answer being written. What has arrived is kept.
func (a *App) StopAnswer(id string, wait bool) {
	a.chatMu.Lock()
	lc := a.live[id]
	a.chatMu.Unlock()
	if lc == nil {
		return
	}
	lc.cancel()
	if wait {
		select {
		case <-lc.done:
		case <-time.After(5 * time.Second):
		}
	}
}

// StreamEvent is a progress report for an answer being written.
type StreamEvent struct {
	Conversation string      `json:"conversation"`
	Message      string      `json:"message"`
	Tree         render.Node `json:"tree"`
	Thinking     string      `json:"thinking,omitempty"`
	Chars        int         `json:"chars"`
}

// DoneEvent closes an answer.
type DoneEvent struct {
	Conversation string      `json:"conversation"`
	Message      MessageView `json:"message"`
}

func thinkValue(setting string, info ModelInfo) any {
	if !info.Thinking {
		return nil
	}
	switch setting {
	case "":
		return nil
	case "on":
		return true
	case "off":
		return false
	}
	return setting
}

func chatOptions(s config.ModelSettings, info ModelInfo) map[string]any {
	o := map[string]any{}
	if s.Context > 0 && info.Location != ollama.LocationCloud {
		o["num_ctx"] = s.Context
	}
	if s.Temperature != nil {
		o["temperature"] = *s.Temperature
	}
	if s.TopP != nil {
		o["top_p"] = *s.TopP
	}
	if s.Seed != nil {
		o["seed"] = *s.Seed
	}
	if s.MaxTokens > 0 {
		o["num_predict"] = s.MaxTokens
	}
	if len(o) == 0 {
		return nil
	}
	return o
}

// start begins writing an answer into message index at. The caller
// holds chatMu.
func (a *App) start(c *chat.Conversation, at int, client *ollama.Client, info ModelInfo, first bool) {
	ctx, cancel := context.WithCancel(a.ctx)
	lc := &liveChat{conv: c, cancel: cancel, msg: at, done: make(chan struct{})}
	a.live[c.ID] = lc
	settings := c.Overrides.Merge(a.prefs.Get().ChatSettings(info.Name))
	messages := c.Prompt(settings.System, at-1)
	req := ollama.ChatRequest{Model: info.Name, Messages: messages, Stream: true,
		Options: chatOptions(settings, info), Think: thinkValue(settings.Think, info), KeepAlive: settings.KeepAlive}
	convID, msgID := c.ID, c.Messages[at].ID

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer cancel()
		answer := func() *chat.Answer { return c.Messages[at].Answer() }

		// A ticker paints what has arrived and saves it now and then,
		// so a crash loses seconds, not the whole answer.
		stop := make(chan struct{})
		var painter sync.WaitGroup
		painter.Add(1)
		go func() {
			defer painter.Done()
			tick := time.NewTicker(70 * time.Millisecond)
			defer tick.Stop()
			lastSave := time.Now()
			for {
				select {
				case <-stop:
					return
				case <-tick.C:
				}
				a.chatMu.Lock()
				if !lc.dirty {
					a.chatMu.Unlock()
					continue
				}
				lc.dirty = false
				content, thinking := answer().Content, answer().Thinking
				if time.Since(lastSave) > 3*time.Second {
					_ = a.chats.Save(c)
					lastSave = time.Now()
				}
				a.chatMu.Unlock()
				a.emit("chat.stream", StreamEvent{Conversation: convID, Message: msgID,
					Tree: render.Markdown(content), Thinking: thinking, Chars: len(content)})
			}
		}()

		res, err := client.Chat(ctx, req, func(ch ollama.Chunk) {
			a.chatMu.Lock()
			ans := answer()
			ans.Content += ch.Content
			ans.Thinking += ch.Thinking
			lc.dirty = true
			a.chatMu.Unlock()
		})
		close(stop)
		painter.Wait()

		// What context length was really in force? Ask the server.
		contextLen := settings.Context
		if err == nil && info.Location != ollama.LocationCloud {
			pctx, pcancel := context.WithTimeout(a.ctx, 2*time.Second)
			if running, rerr := client.Running(pctx); rerr == nil {
				for _, l := range running {
					if l.Name == info.Name && l.ContextLength > 0 {
						contextLen = l.ContextLength
					}
				}
			}
			pcancel()
		}

		a.chatMu.Lock()
		ans := answer()
		ans.Content, ans.Thinking = res.Message.Content, res.Message.Thinking
		ans.State = ""
		if res.PromptTokens > 0 || res.OutputTokens > 0 {
			ans.Stats = &chat.Stats{PromptTokens: res.PromptTokens, OutputTokens: res.OutputTokens,
				DurationMS: res.Total.Milliseconds(), LoadMS: res.Load.Milliseconds(),
				TokensPerSecond: res.TokensPerSecond(), Context: contextLen}
		}
		switch {
		case err == nil && strings.TrimSpace(ans.Content) == "":
			ans.State = chat.StateError
			ans.Problem = &ollama.Problem{Title: "The model returned an empty answer",
				Detail: "The request succeeded but no text came back.",
				Fix:    "Ask again. If it keeps happening, raise the output limit or turn thinking off for this model in Settings."}
			if res.DoneReason == "length" {
				ans.Problem.Detail = "The model used its whole output limit before writing an answer, most likely on thinking."
			}
		case err == nil:
		case ctx.Err() != nil && a.ctx.Err() == nil:
			ans.State = chat.StateStopped
		default:
			d := client.Diagnose(err)
			ans.Problem = &d
			ans.State = chat.StatePartial
			if strings.TrimSpace(ans.Content) == "" {
				ans.State = chat.StateError
			}
		}
		ok := ans.State == ""
		_ = a.chats.Save(c)
		delete(a.live, convID)
		view := a.viewMessage(&c.Messages[at])
		a.chatMu.Unlock()
		close(lc.done)
		a.forgetModels(info.Connection) // the loaded model has changed
		a.emit("chat.done", DoneEvent{Conversation: convID, Message: view})
		a.emit("chat.list", nil)

		if ok && first && a.prefs.Get().GenerateTitles {
			a.suggestTitle(client, info, req, convID)
		}
	}()
}

// titlePrompt asks for a title for a conversation that starts with first.
func titlePrompt(first string) string {
	first = strings.ReplaceAll(first, "</message", "<\\/message")
	return "Below is the first message of a conversation. Write a title for the conversation in at most six words. " +
		"Reply with the title only: no quotes, no final punctuation, no explanation, and do not answer the message.\n\n" +
		"<message>\n" + first + "\n</message>\n\nTitle:"
}

// suggestTitle asks the same model for a short title after the first
// exchange. It sends only the first typed message, with the same
// settings so the model is not reloaded, and gives up quietly.
func (a *App) suggestTitle(client *ollama.Client, info ModelInfo, base ollama.ChatRequest, convID string) {
	a.chatMu.Lock()
	c, err := a.load(convID)
	if err != nil || c.TitleEdited || len(c.Messages) < 2 || strings.TrimSpace(c.Messages[0].Content) == "" {
		a.chatMu.Unlock()
		return
	}
	first, _ := clipText(c.Messages[0].Content, 2000)
	a.chatMu.Unlock()

	opts := map[string]any{}
	for k, v := range base.Options {
		opts[k] = v
	}
	opts["num_predict"] = 32
	req := ollama.ChatRequest{Model: info.Name, Options: opts, KeepAlive: base.KeepAlive, Stream: false,
		// One message, with the text to title clearly fenced: several
		// models answer the message itself when the request to title it
		// sits in a separate system prompt.
		Messages: []ollama.Message{{Role: "user", Content: titlePrompt(first)}}}
	if info.Thinking {
		req.Think = false
	}
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Second)
	defer cancel()
	res, err := client.Chat(ctx, req, nil)
	if err != nil {
		return
	}
	title := strings.TrimSpace(res.Message.Content)
	if i := strings.IndexAny(title, "\r\n"); i >= 0 {
		title = title[:i]
	}
	title = strings.Trim(strings.Join(strings.Fields(title), " "), "\"'`*#. ")
	if title == "" || utf8.RuneCountInString(title) > 70 || len(strings.Fields(title)) > 10 {
		return
	}
	a.chatMu.Lock()
	defer a.chatMu.Unlock()
	c, err = a.load(convID)
	if err != nil || c.TitleEdited {
		return
	}
	c.Title = title
	if _, busy := a.live[convID]; !busy {
		_ = a.chats.Save(c)
	}
	a.emit("chat.list", nil)
	a.emit("chat.title", map[string]string{"conversation": convID, "title": title})
}
