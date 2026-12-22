package main

import (
	"log/slog"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
)

type ruleStore struct {
	current atomic.Pointer[RuleSet]
	dirs    []string
	log     *slog.Logger
	reloads atomic.Uint64
}

func newRuleStore(dirs []string, log *slog.Logger) *ruleStore {
	return &ruleStore{dirs: dirs, log: log}
}

func (s *ruleStore) Load() {
	set, errs := loadRuleSet(s.dirs)
	for _, err := range errs {
		s.log.Warn("rule load issue", "err", err)
	}
	if set.Files == 0 && len(errs) > 0 {
		if prev := s.current.Load(); prev != nil {
			s.log.Error("no valid rule files, keeping previous rule set", "hash", prev.Hash)
			return
		}
	}
	s.current.Store(set)
	s.reloads.Add(1)
	s.log.Info("rules loaded", "rules", len(set.Rules), "files", set.Files, "hash", set.Hash)
}

func (s *ruleStore) Get() *RuleSet {
	return s.current.Load()
}

func (s *ruleStore) Watch() error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer func() { _ = watcher.Close() }()

	addDirs := func() {
		for _, dir := range s.dirs {
			if err := watcher.Add(dir); err != nil && !os.IsNotExist(err) {
				s.log.Warn("watch dir", "dir", dir, "err", err)
			}
		}
	}
	addDirs()

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGHUP)

	debounce := time.NewTimer(time.Hour)
	debounce.Stop()
	reload := func() {
		if !debounce.Stop() {
			select {
			case <-debounce.C:
			default:
			}
		}
		debounce.Reset(300 * time.Millisecond)
	}

	for {
		select {
		case event, ok := <-watcher.Events:
			if !ok {
				return nil
			}
			if event.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) != 0 {
				reload()
			}
		case err, ok := <-watcher.Errors:
			if !ok {
				return nil
			}
			s.log.Warn("watcher error", "err", err)
		case <-sigs:
			s.log.Info("SIGHUP received, reloading rules")
			s.Load()
		case <-debounce.C:
			s.Load()
			addDirs()
		}
	}
}
