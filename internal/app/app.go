// Package app is the service layer between the interface and the rest
// of Aylmeri. The desktop front end calls it through one bridge; it
// answers with plain data and reports progress through events. Every
// decision about what is allowed is made here or below, never in the
// interface.
package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/montagoc/aylmeri"
	"github.com/montagoc/aylmeri/internal/chat"
	"github.com/montagoc/aylmeri/internal/config"
	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/render"
)

// Options configure an App.
type Options struct {
	Paths   config.Paths
	Secrets config.Secrets
	// Emit delivers an event to the interface. It must not block.
	Emit func(name string, data any)
}

// App is the running application.
type App struct {
	paths   config.Paths
	prefs   *config.Store
	secrets config.Secrets
	chats   *chat.Store
	emitFn  func(string, any)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	migration *config.Migration

	chatMu  sync.Mutex
	live    map[string]*liveChat // conversations with an answer being written
	staged  map[string]chat.Attachment
	stageMu sync.Mutex

	modelMu    sync.Mutex
	modelCache map[string]cachedModels
	showCache  map[string]ollama.Details

	pullMu sync.Mutex
	pulls  map[string]context.CancelFunc

	taskMu    sync.Mutex
	liveTasks map[string]*liveTask

	ext extensions
}

// New opens the application's files and brings a 0.3 workspace forward.
func New(opt Options) (*App, error) {
	if err := opt.Paths.Ensure(); err != nil {
		return nil, fmt.Errorf("could not create Aylmeri's folders: %w", err)
	}
	prefs, err := config.OpenStore(opt.Paths.Preferences())
	if err != nil {
		return nil, err
	}
	migration, err := config.Migrate(opt.Paths, prefs)
	if err != nil {
		return nil, fmt.Errorf("could not bring the earlier workspace forward: %w", err)
	}
	chats, err := chat.OpenStore(opt.Paths.Conversations())
	if err != nil {
		return nil, err
	}
	if opt.Secrets == nil {
		opt.Secrets = &config.MemorySecrets{}
	}
	if opt.Emit == nil {
		opt.Emit = func(string, any) {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{paths: opt.Paths, prefs: prefs, secrets: opt.Secrets, chats: chats, emitFn: opt.Emit,
		ctx: ctx, cancel: cancel, migration: migration,
		live: map[string]*liveChat{}, staged: map[string]chat.Attachment{},
		modelCache: map[string]cachedModels{}, showCache: map[string]ollama.Details{},
		pulls: map[string]context.CancelFunc{}, liveTasks: map[string]*liveTask{}}
	a.recoverInterrupted()
	if err := a.openExtensions(); err != nil {
		cancel()
		return nil, err
	}
	return a, nil
}

// Close stops everything in flight and waits for it to be saved.
func (a *App) Close() {
	a.cancel()
	done := make(chan struct{})
	go func() { a.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

func (a *App) emit(name string, data any) { a.emitFn(name, data) }

// Paths returns where the application keeps its files.
func (a *App) Paths() config.Paths { return a.paths }

// Boot is what the interface needs to draw its first frame.
type Boot struct {
	Version     string             `json:"version"`
	Preferences config.Preferences `json:"preferences"`
	Migration   *config.Migration  `json:"migration,omitempty"`
	Paths       config.Paths       `json:"paths"`
	Window      map[string]any     `json:"window"`
}

// Boot returns the starting state.
func (a *App) Boot() Boot {
	return Boot{Version: aylmeri.Version, Preferences: a.prefs.Get(), Migration: a.migration,
		Paths: a.paths, Window: a.WindowState()}
}

// Preferences returns the current preferences.
func (a *App) Preferences() config.Preferences { return a.prefs.Get() }

// UpdatePreferences applies a change and tells the interface.
func (a *App) UpdatePreferences(change func(*config.Preferences)) (config.Preferences, error) {
	p, err := a.prefs.Update(change)
	if err == nil {
		a.emit("preferences", p)
	}
	return p, err
}

// Render parses Markdown into the tree the interface draws.
func Render(markdown string) render.Node { return render.Markdown(markdown) }
