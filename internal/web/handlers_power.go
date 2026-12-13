package web

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"scribbles/internal/power"
	"scribbles/internal/store"
)

// PowerNode is one host on the power page.
type PowerNode struct {
	Name       string
	Power      string
	Reachable  bool
	LastSeen   string
	Protected  bool
	ActiveJobs int
	Error      string
}

// PowerView is the infrastructure power page payload.
type PowerView struct {
	Nodes       []PowerNode
	History     []store.PowerEvent
	Configured  bool
	Protected   []string
	BridgeError string
}

// activeJobsByWorker counts jobs that a power-off would interrupt.
func (s *Server) activeJobsByWorker(ctx context.Context) map[string]int {
	counts := map[string]int{}
	for _, status := range []string{"RUNNING", "SUBMITTING", "QUEUED"} {
		rows, err := s.store.ListJobs(ctx, store.JobFilter{Status: status, Limit: 500})
		if err != nil {
			continue
		}
		for _, row := range rows {
			worker := strings.TrimSpace(row.Job.WorkerID)
			if worker == "" {
				worker = "(unclaimed)"
			}
			counts[worker]++
		}
	}
	return counts
}

// handlePower renders the power controls with live bridge state.
func (s *Server) handlePower(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	client := power.New(s.cfg.PowerURL, s.cfg.PowerToken)
	view := PowerView{Configured: client.Enabled(), Protected: s.cfg.PowerProtected}

	byName := map[string]power.Node{}
	if client.Enabled() {
		statusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		nodes, err := client.Status(statusCtx)
		cancel()
		if err != nil {
			view.BridgeError = err.Error()
		}
		for _, n := range nodes {
			byName[n.Name] = n
		}
	}

	names := append([]string{}, s.cfg.PowerNodes...)
	for name := range byName {
		found := false
		for _, configured := range names {
			if configured == name {
				found = true
				break
			}
		}
		if !found {
			names = append(names, name)
		}
	}
	if !client.Enabled() {
		names = s.cfg.PowerNodes
	}
	sort.Strings(names)

	protected := map[string]bool{}
	for _, name := range s.cfg.PowerProtected {
		protected[name] = true
	}
	active := s.activeJobsByWorker(ctx)
	for _, name := range names {
		node := PowerNode{Name: name, Protected: protected[name], ActiveJobs: active[name]}
		if state, ok := byName[name]; ok {
			node.Power = state.Power
			node.Reachable = state.Reachable
			node.LastSeen = state.LastSeen
			node.Error = state.Error
			if node.Power == "" {
				node.Power = "unknown"
			}
		} else if client.Enabled() {
			node.Error = "not reported by the bridge"
			node.Power = "unknown"
		}
		view.Nodes = append(view.Nodes, node)
	}
	view.History, _ = s.store.ListPowerEvents(ctx, 40)
	s.render(w, r, "power", "Power", view)
}

// handlePowerAction sends one power command. Off and restart require an
// explicit confirmation, are refused for protected nodes, and warn when jobs
// are active; every attempt is written to the audit log.
func (s *Server) handlePowerAction(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	node := strings.TrimSpace(r.PathValue("node"))
	action := strings.ToLower(strings.TrimSpace(r.PathValue("action")))
	actor := clientActor(r)
	record := func(outcome, detail string) {
		_ = s.store.RecordPowerEvent(ctx, store.PowerEvent{
			Node: node, Action: action, Outcome: outcome, Detail: detail, Actor: actor,
		})
	}
	if node == "" || !power.ValidAction(action) {
		record("refused", "invalid node or action")
		s.errorRedirect(w, r, "/power", errors.New("invalid power command"))
		return
	}
	if action != "on" && r.PostFormValue("confirm") != "1" {
		record("refused", "confirmation missing")
		s.errorRedirect(w, r, "/power", errors.New("tick the confirmation box before switching power"))
		return
	}
	for _, name := range s.cfg.PowerProtected {
		if strings.EqualFold(name, node) {
			record("refused", "protected node: power-off keeps the control plane reachable")
			s.flashRedirect(w, r, "/power", node+" is protected and cannot be switched off from the Board")
			return
		}
	}
	if action != "on" {
		if n := s.activeJobsByWorker(ctx)[node]; n > 0 && r.PostFormValue("force") != "1" {
			record("refused", "active workloads on the node")
			s.errorRedirect(w, r, "/power", errors.New(node+" has active workloads; drain or cancel them, or force the operation"))
			return
		}
	}
	client := power.New(s.cfg.PowerURL, s.cfg.PowerToken)
	if err := client.Command(ctx, node, action); err != nil {
		record("failed", err.Error())
		s.errorRedirect(w, r, "/power", err)
		return
	}
	detail := "request accepted by the bridge"
	if action != "on" && r.PostFormValue("force") == "1" {
		detail += " (forced while workloads were active)"
	}
	record("sent", detail)
	s.flashRedirect(w, r, "/power", strings.ToUpper(action)+" sent to "+node)
}

// clientActor identifies the caller for the audit log.
func clientActor(r *http.Request) string {
	if addr := strings.TrimSpace(r.RemoteAddr); addr != "" {
		return addr
	}
	return "board"
}
