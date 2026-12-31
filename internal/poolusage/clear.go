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
			h.answerClear(ctx, path, conn)
		}
	}()
	return nil
}

func (h *Handler) answerClear(ctx context.Context, socket string, conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(clearDeadline))
	line, err := bufio.NewReader(io.LimitReader(conn, clearRequestLimit)).ReadString('\n')
	if err != nil {
		return
	}
	index, who, _ := strings.Cut(strings.TrimSpace(line), " ")
	_, _ = fmt.Fprintln(conn, h.clearEmptyMark(ctx, socket, index, who))
}

// clearEmptyMark logs every request, also a refused one.
func (h *Handler) clearEmptyMark(ctx context.Context, socket, index, who string) string {
	who = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(" .:_%-", r) {
			return r
		}
		return -1
	}, who))
	id, provider := "", "unknown"
	h.mu.RLock()
	for filename, st := range h.accounts {
		if index != "" && h.accountIndex(filename) == index {
			id, provider = filename, string(st.Meta.Provider)
		}
	}
	h.mu.RUnlock()
	answer := ""
	switch {
	case who == "":
		who, answer = "nobody named", "refused: say who asks"
	case id == "":
		answer = "refused: no such account"
	default:
		answer = h.releaseSpaced(ctx, id, socket+"."+index)
	}
	if strings.Trim(index, "0123456789abcdef") != "" || index == "" || len(index) > 64 {
		index = "invalid"
	}
	log.Infof("[pool-usage] empty mark of the %s account with index %s: %s, asked by %s", provider, index, answer, who)
	return answer
}

// releaseSpaced keeps the time of the last clear as the age of a file next to the
// socket, so that a restart of the proxy does not shorten the spacing.
func (h *Handler) releaseSpaced(ctx context.Context, id, stamp string) string {
	if info, err := os.Stat(stamp); err == nil && h.now().Sub(info.ModTime()) < clearSpacing {
		return "refused: cleared less than 10 minutes ago"
	}
	now := h.now()
	if err := errors.Join(os.WriteFile(stamp, nil, 0o600), os.Chtimes(stamp, now, now)); err != nil {
		log.Errorf("[pool-usage] note the time of a cleared mark: %v", err)
		return "refused: the proxy cannot note the time"
	}
	if !h.manager.ReleaseWaitingAccount(ctx, id) {
		_ = os.Remove(stamp)
		return "refused: not marked as empty, or blocked for another reason"
	}
	return "cleared"
}
