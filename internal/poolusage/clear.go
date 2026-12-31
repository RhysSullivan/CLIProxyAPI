package poolusage

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

const (
	clearRequestLimit = 256
	clearDeadline     = 5 * time.Second
	// An account cleared by hand cannot be cleared again before this has passed.
	clearSpacing = 10 * time.Minute
)

// serveClear opens a Unix socket that can do one thing: end the empty mark
// (credential quota) of one listed account. It is off unless POOL_CLEAR_SOCKET
// names a path in a directory that only the proxy's own user can enter.
//
// A request is one line, "INDEX WHO", with the account's index from /pool/usage
// and the caller's name for the log. The answer is one line.
func (h *Handler) serveClear(ctx context.Context, path string) error {
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !dir.IsDir() || dir.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("others can enter the directory of %s", path)
	}
	// A killed process leaves its socket behind.
	if old, errStat := os.Lstat(path); errStat == nil {
		if old.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("%s is not a socket", path)
		}
		if errRemove := os.Remove(path); errRemove != nil {
			return errRemove
		}
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err = os.Chmod(path, 0o600); err != nil {
		return errors.Join(err, listener.Close())
	}
	context.AfterFunc(ctx, func() { _ = listener.Close() })
	go func() {
		for {
			conn, errAccept := listener.Accept()
			if ctx.Err() != nil {
				return
			}
			if errAccept != nil {
				log.Warnf("[pool-usage] clear socket: %v", errAccept)
				time.Sleep(time.Second)
				continue
			}
			h.answerClear(ctx, conn)
		}
	}()
	return nil
}

func (h *Handler) answerClear(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(clearDeadline))
	line, err := bufio.NewReader(io.LimitReader(conn, clearRequestLimit)).ReadString('\n')
	if err != nil {
		return
	}
	index, who, _ := strings.Cut(strings.TrimSpace(line), " ")
	_, _ = fmt.Fprintln(conn, h.clearEmptyMark(ctx, index, who))
}

// clearEmptyMark logs every use, also a refused one.
func (h *Handler) clearEmptyMark(ctx context.Context, index, who string) string {
	who = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(" .:_%-", r) {
			return r
		}
		return -1
	}, who)
	if strings.TrimSpace(who) == "" {
		return "refused: say who asks"
	}
	id, provider := "", ""
	h.mu.RLock()
	for filename, st := range h.accounts {
		if index != "" && h.accountIndex(filename) == index {
			id, provider = filename, string(st.Meta.Provider)
		}
	}
	h.mu.RUnlock()
	if id == "" {
		log.Warnf("[pool-usage] empty mark not cleared: unknown account, asked by %s", who)
		return "refused: no such account"
	}
	h.mu.Lock()
	st := h.accounts[id]
	early := st == nil || h.now().Before(st.NextClear)
	h.mu.Unlock()
	answer := "cleared"
	switch {
	case early:
		answer = "refused: cleared less than 10 minutes ago"
	case !h.manager.ReleaseWaitingAccount(ctx, id):
		answer = "refused: not marked as empty, or blocked for another reason"
	default:
		h.mu.Lock()
		if st = h.accounts[id]; st != nil {
			st.NextClear = h.now().Add(clearSpacing)
		}
		h.mu.Unlock()
	}
	log.Infof("[pool-usage] empty mark of the %s account with index %s: %s, asked by %s", provider, index, answer, who)
	return answer
}
