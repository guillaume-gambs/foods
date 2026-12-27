package server

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Event categories, used as filters in the admin log page.
const (
	logAuth    = "auth"    // logins and logouts
	logAccount = "account" // what people change on their own account
	logRequest = "request" // account requests and suggestions
	logFamily  = "family"  // family life; friendships are not logged
	logAdmin   = "admin"   // admin actions
	logWarning = "warning" // failed logins and reached limits
	logSystem  = "system"  // server messages and errors
)

const eventRetentionDays = 90

type event struct {
	at, category, message, ip string
}

// eventLog writes events from a single goroutine: a request never waits for the
// log, even while it holds the database write lock.
type eventLog struct {
	db    *sql.DB
	queue chan event
	sync  chan chan struct{}
}

func newEventLog(db *sql.DB) *eventLog {
	l := &eventLog{db: db, queue: make(chan event, 256), sync: make(chan chan struct{})}
	go l.run()
	return l
}

func (l *eventLog) run() {
	var pruned time.Time
	for {
		select {
		case e := <-l.queue:
			if time.Since(pruned) > 24*time.Hour {
				pruned = time.Now()
				l.exec(`DELETE FROM event_log WHERE at < datetime('now', ?)`,
					fmt.Sprintf("-%d days", eventRetentionDays))
			}
			l.insert(e)
		case done := <-l.sync:
			for len(l.queue) > 0 {
				l.insert(<-l.queue)
			}
			close(done)
		}
	}
}

func (l *eventLog) insert(e event) {
	l.exec(`INSERT INTO event_log (at, category, message, ip) VALUES (?, ?, ?, ?)`,
		e.at, e.category, e.message, e.ip)
}

// exec reports errors on stderr directly: the log package may write back here.
func (l *eventLog) exec(query string, args ...any) {
	if _, err := l.db.Exec(query, args...); err != nil {
		fmt.Fprintln(os.Stderr, "event log:", err)
	}
}

func (l *eventLog) add(category, message, ip string) {
	select {
	case l.queue <- event{time.Now().UTC().Format(sqlTimeLayout), category, message, ip}:
	default:
		fmt.Fprintln(os.Stderr, "event log: queue full, dropped:", message)
	}
}

// flush waits until the events queued so far are written.
func (l *eventLog) flush() {
	done := make(chan struct{})
	l.sync <- done
	<-done
}

// Write makes the event log an output of the standard log package.
func (l *eventLog) Write(p []byte) (int, error) {
	line := strings.TrimSpace(string(p))
	if len(line) > 20 && line[4] == '/' && line[7] == '/' {
		line = line[20:] // the timestamp set by the log package
	}
	l.add(logSystem, line, "")
	return len(p), nil
}

// Close writes the last events. Call it once the HTTP server has stopped.
func (s *Server) Close() { s.events.flush() }

// LogWriter copies server messages to the log readable by admins. Do not install
// it before the bootstrap is done: that one may print a generated password.
func (s *Server) LogWriter() io.Writer { return s.events }

// logEvent records what a request did. Never pass it a password or what someone
// typed as an unknown username, which may be one.
func (s *Server) logEvent(r *http.Request, category, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if u := currentUser(r); u != nil && u.ImpersonatedBy != "" {
		message += " (par " + u.ImpersonatedBy + ")"
	}
	s.events.add(category, message, s.clientIP(r))
}

// username names a user in the log.
func (s *Server) username(r *http.Request, id int64) string {
	var name string
	if err := s.db.QueryRowContext(r.Context(), `SELECT username FROM users WHERE id = ?`, id).Scan(&name); err != nil {
		return fmt.Sprintf("n°%d", id)
	}
	return name
}

type loggedEvent struct {
	ID       int64  `json:"id"`
	At       string `json:"at"`
	Category string `json:"category"`
	Message  string `json:"message"`
	IP       string `json:"ip"`
}

// handleLogs returns the latest events, newest first, with the server status.
// Filters: category, q (text), before (id, for older pages).
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	s.events.flush()
	query := r.URL.Query()
	before, err := strconv.ParseInt(query.Get("before"), 10, 64)
	if err != nil {
		before = 1 << 62
	}
	events, err := queryAll(r.Context(), s.db, func(v *loggedEvent) []any {
		return []any{&v.ID, &v.At, &v.Category, &v.Message, &v.IP}
	}, `
		SELECT id, at, category, message, ip FROM event_log
		WHERE id < ?1 AND (?2 = '' OR category = ?2)
		  AND (?3 = '' OR instr(unicode_lower(message || ' ' || ip), unicode_lower(?3)) > 0)
		ORDER BY id DESC LIMIT 200`, before, query.Get("category"), query.Get("q"))
	if err != nil {
		serverError(w, err)
		return
	}

	var status struct {
		Uptime   int64  `json:"uptime_seconds"`
		Memory   uint64 `json:"memory_bytes"`
		Database int64  `json:"database_bytes"`
		Accounts int    `json:"accounts"`
	}
	if err := s.db.QueryRowContext(r.Context(), `
		SELECT (SELECT page_count FROM pragma_page_count()) * (SELECT page_size FROM pragma_page_size()),
		       (SELECT COUNT(*) FROM users WHERE status = 'active')`).
		Scan(&status.Database, &status.Accounts); err != nil {
		serverError(w, err)
		return
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	status.Memory = mem.Sys
	status.Uptime = int64(time.Since(s.started).Seconds())
	writeJSON(w, map[string]any{"events": events, "status": status})
}

// handleDeleteLogs deletes the events older than ?days= days, all of them for 0.
// The deletion is itself logged.
func (s *Server) handleDeleteLogs(w http.ResponseWriter, r *http.Request) {
	u := s.requireAdmin(w, r)
	if u == nil || !s.confirmed(w, r) {
		return
	}
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 0 || days > eventRetentionDays {
		http.Error(w, "invalid number of days", http.StatusBadRequest)
		return
	}
	s.events.flush()
	res, err := s.db.ExecContext(r.Context(),
		`DELETE FROM event_log WHERE ?1 = 0 OR at < datetime('now', '-' || ?1 || ' days')`, days)
	if err != nil {
		serverError(w, err)
		return
	}
	n, _ := res.RowsAffected()
	what := "tout le journal"
	if days > 0 {
		what = fmt.Sprintf("le journal de plus de %d jours", days)
	}
	s.logEvent(r, logAdmin, "%s a effacé %s (%d lignes)", u.Username, what, n)
	w.WriteHeader(http.StatusNoContent)
}
