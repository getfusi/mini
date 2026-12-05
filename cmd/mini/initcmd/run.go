package initcmd

import (
	"context"
	"log"
	"slices"
	"strings"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
)

// Run is one init run, from its first save to its report. The servers it adds wait in a stage until
// Finish commits them to mini, or a login moves one there first. Checking and ChecksChanged are safe from any goroutine; the other
// methods belong to one.
type Run struct {
	Plan    Plan
	setup   Setup
	stage   *stage
	session *session
	last    syncResult
	// finished: Finish committed the run, so Close keeps everything in mini.
	finished bool
}

func (s Setup) Start(p Plan) *Run {
	st := newStage(s.ConfigDir)
	session := newSession(
		sessionParams{ConfigDir: st.dir, MiniDir: s.ConfigDir, Probe: s.probe(), Discover: s.discover()},
	)
	return &Run{Plan: p, setup: s, stage: st, session: session}
}

// Save stages the plan's servers and starts the checks that say how each server logs in. It returns the servers
// it removed, credentials included, so a login done for them no longer applies.
func (r *Run) Save() (removed []string) {
	adds := r.Plan.adds()
	if err := r.stage.create(); err != nil {
		r.last = syncResult{Failed: failedAll(adds.write, err)}
		return nil
	}
	r.stage.touch()
	r.last = r.session.Sync(adds.write, adds.setupComments)
	return r.last.Removed
}

func failedAll(servers []config.ServerConfig, err error) []ServerError {
	var failed []ServerError
	for _, sc := range servers {
		failed = append(failed, ServerError{Name: sc.Name, Err: err})
	}
	return failed
}

// SaveFailures are the servers the last save couldn't add, change or remove.
func (r *Run) SaveFailures() []ServerError {
	return r.last.Failed
}

// Added names the servers this run adds to mini, less any unticked since.
func (r *Run) Added() []string {
	return r.session.Written()
}

// PrepareLogin returns the config dir server's login saves to. A server this run adds moves from the
// stage into mini first, so mini runs the login and sends the browser on to the server's tools; one
// that can't move logs in to the stage.
func (r *Run) PrepareLogin(server string) string {
	if !slices.Contains(r.session.Staged(), server) {
		return r.setup.ConfigDir
	}
	if err := r.stage.moveToMini(server); err != nil {
		log.Printf("init: move %s into mini for its login: %v", server, err)
		return r.stage.dir
	}
	r.session.markInMini(server)
	return r.setup.ConfigDir
}

// ServerStatuses are mini's servers with the ones this run adds.
func (r *Run) ServerStatuses() ([]ServerStatus, error) {
	findings := r.session.Findings()
	inMini, err := ServerStatuses(r.setup.ConfigDir, findings)
	if err != nil || !r.stage.created {
		return inMini, err
	}
	added, err := ServerStatuses(r.stage.dir, findings)
	all := slices.Concat(inMini, added)
	slices.SortFunc(all, func(a, b ServerStatus) int { return strings.Compare(a.Name, b.Name) })
	return all, err
}

// Checking names the servers whose OAuth or registration check is still running.
func (r *Run) Checking() map[string]bool {
	return r.session.Running()
}

// ChecksChanged receives after a check starts or finishes; a receive may cover several.
func (r *Run) ChecksChanged() <-chan struct{} {
	return r.session.Changed()
}

// Finish lets the checks end, commits the staged servers, and connects the agents before
// reporting: the report reads both the servers and the agents' configs.
func (r *Run) Finish(ctx context.Context, connect ConnectParams) Report {
	r.session.WaitChecks()
	committed := r.stage.commit(r.session.Staged())
	committed.committed = slices.Sorted(slices.Values(slices.Concat(committed.committed, r.session.MovedToMini())))
	r.finished = true
	r.discardStage()
	connected := r.setup.connectAgents(ctx, connect)
	report := r.report(committed)
	report.Connected = connected
	return report
}

// Close cancels any check still running and discards what Finish didn't commit. A run that quits keeps
// the servers it moved into mini whose login was saved, and returns their names; the others go.
func (r *Run) Close() (kept []string) {
	r.session.Close()
	if !r.finished {
		kept = r.keepSignedIn()
	}
	r.discardStage()
	return kept
}

func (r *Run) keepSignedIn() (kept []string) {
	for _, name := range r.session.MovedToMini() {
		_, err := auth.LoadLogin(r.setup.ConfigDir, name)
		if !auth.IsNotFound(err) {
			kept = append(kept, name)
			continue
		}
		if err := ops.RemoveServer(r.setup.ConfigDir, name); err != nil {
			log.Printf("init: remove %s, whose login didn't finish: %v", name, err)
			kept = append(kept, name)
		}
	}
	return kept
}

func (r *Run) discardStage() {
	if err := r.stage.discard(); err != nil {
		log.Printf("init: remove %s: %v", r.stage.dir, err)
	}
}

func (r *Run) report(c commitResult) Report {
	p := r.Plan
	report := r.setup.report()
	report.Import = p.Import.keepOnly(p.Import.importedOf(c.committed))
	report.Added = c.committed
	adds := p.adds()
	report.AlreadyConfigured, report.AddCoveredByImport = adds.alreadyConfigured, adds.coveredByImport
	report.WriteErrors = slices.Concat(r.last.Failed, c.failed)
	report.Servers, report.ReadServersErr = ServerStatuses(r.setup.ConfigDir, r.session.Findings())
	return report
}
