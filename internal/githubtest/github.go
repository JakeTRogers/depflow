// Package githubtest provides an in-memory GitHub for tests of code that discovers and processes
// pull requests through gh. A test describes the repository up front, including how it changes over time, and
// the fake answers every call from that state, so no test queues responses in the order a caller
// happens to make its calls.
//
// The fake reads time.Now whenever something happens, so one created inside a testing/synctest
// bubble runs on the bubble's virtual clock. No call blocks on anything but its own context.
package githubtest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// Op names an operation the fake answers.
type Op string

// The operations the fake answers, one per gh call it stands in for.
const (
	OpView     Op = "view"
	OpApprove  Op = "approve"
	OpMerge    Op = "merge"
	OpComment  Op = "comment"
	OpCompare  Op = "compare"
	OpListRuns Op = "list-runs"
	// OpCheckMergeAllowed checks the repository's merge policy for a PR.
	OpCheckMergeAllowed Op = "check-merge-allowed"
	// OpReadCapabilities reads the merge methods the repository enables.
	OpReadCapabilities Op = "read-capabilities"
	// OpListPRs lists the open PRs.
	OpListPRs Op = "list-prs"
	// OpFirstCommits reads the first commit message of each of a set of PRs.
	OpFirstCommits Op = "first-commits"
	// OpListAlerts lists the repository's open Dependabot alerts.
	OpListAlerts Op = "list-alerts"
	// OpListReactions lists the reactions to a comment.
	OpListReactions Op = "list-reactions"
)

// dependabotRebaseRequest is the comment that asks Dependabot for a Dependabot rebase.
const dependabotRebaseRequest = "@dependabot rebase"

// Call records one call the fake received.
type Call struct {
	Op   Op
	Repo repo.Repository
	// Number is the PR the call names, or zero when it names none.
	Number int
	// Branch is the branch ListWorkflowRuns lists, or the head branch CompareBranches compares.
	Branch string
	// Base is the base branch CompareBranches compares against.
	Base string
	// Method is the merge method CheckMergeAllowed checks or MergePullRequest uses.
	Method merge.Method
	// Admin reports whether MergePullRequest asked for an admin merge.
	Admin bool
	// HeadSHA is the head commit MergePullRequest is pinned to.
	HeadSHA string
	// Body is the comment CommentOnPR posts.
	Body string
	// CommentID is the comment ListCommentReactions reads.
	CommentID int64
	// Limit is the most PRs ListOpenPullRequests asks for.
	Limit int
	// Numbers are the PRs FirstCommitMessages asks about.
	Numbers []int
}

// String names the operation and what it acted on, such as "merge #3" or "list-runs main".
func (c Call) String() string {
	switch {
	case c.Number != 0:
		return fmt.Sprintf("%s #%d", c.Op, c.Number)
	case c.Branch != "":
		return fmt.Sprintf("%s %s", c.Op, c.Branch)
	default:
		return string(c.Op)
	}
}

// PR describes a pull request. Empty fields take the defaults noted on them.
type PR struct {
	Number int
	Title  string
	Body   string
	URL    string
	// Author is the login that opened the PR, app/dependabot by default, as gh reports Dependabot.
	Author string
	Labels []string
	Draft  bool
	// FirstCommitMessage is the message of the PR's first commit, where Dependabot records the
	// updated dependencies. A PR without one has no commit for FirstCommitMessages to report.
	FirstCommitMessage string
	// State defaults to OPEN.
	State string
	// Mergeable defaults to MERGEABLE.
	Mergeable string
	// HeadRefName defaults to dependabot/pr-<Number>.
	HeadRefName string
	// HeadSHA is the head commit, pr-<Number>-head by default.
	HeadSHA string
	// BaseRefName defaults to main.
	BaseRefName string
	// BehindBy is how many commits the head branch is behind its base.
	BehindBy int
	// Checks are the status checks every head commit of the PR runs, timed from its push.
	Checks []Check
	// RebaseResponse is how Dependabot answers a Dependabot rebase request on the PR.
	RebaseResponse RebaseResponse
}

// RebaseResponse is how Dependabot answers a "@dependabot rebase" comment on an open PR. The zero
// value acknowledges the request and rebases the branch at once.
type RebaseResponse struct {
	// Ignored makes Dependabot ignore the request: it neither acknowledges it nor rebases the branch.
	Ignored bool
	// AckAfter is how long after the comment Dependabot acknowledges it with a +1 reaction.
	AckAfter time.Duration
	// RebaseAfter is how long after the comment Dependabot rebases the branch, unless the PR is no
	// longer open by then.
	RebaseAfter time.Duration
}

// Check is a status check on a PR's head commit.
type Check struct {
	Name string
	// Context names a commit status rather than a check run.
	Context string
	// Conclusion is the check's result once it completes, such as success or failure. A check
	// without one never completes.
	Conclusion string
	// After is how long after its commit is pushed the check completes.
	After time.Duration
}

// Run is a workflow run on a branch.
type Run struct {
	Name string
	// Event is what triggered the run, push by default.
	Event   string
	HeadSHA string
	// Conclusion is the run's result once it completes, such as success or failure. A run without
	// one never completes.
	Conclusion string
	// After is how long after it starts the run completes.
	After time.Duration
}

// GitHub is an in-memory stand-in for the repository a run targets. It satisfies discovery's
// Source port and the executor's Operator interface. The zero value is not usable; call New.
type GitHub struct {
	mu           sync.Mutex
	prs          map[int]*pullRequest
	alerts       []githubcli.DependabotAlert
	runs         map[string][]startedRun
	postMergeCI  map[string][]Run
	capabilities *githubcli.MergeCapabilities
	failures     map[failure]error
	hangs        map[Op]bool
	changes      []change
	onView       func(githubcli.PRDetail)
	calls        []Call
	// comments holds the reactions to each comment posted, by comment ID.
	comments map[int64][]githubcli.Reaction
}

type failure struct {
	op     Op
	number int
}

type change struct {
	due time.Time
	fn  func()
}

type pullRequest struct {
	PR
	pushedAt time.Time
	mergeSHA string
}

type startedRun struct {
	Run
	startedAt time.Time
}

// New returns a fake with no pull requests and no workflow runs.
func New() *GitHub {
	return &GitHub{
		prs:         make(map[int]*pullRequest),
		runs:        make(map[string][]startedRun),
		postMergeCI: make(map[string][]Run),
		failures:    make(map[failure]error),
		hangs:       make(map[Op]bool),
		comments:    make(map[int64][]githubcli.Reaction),
	}
}

// AddPR adds pr, its head commit pushed now.
func (g *GitHub) AddPR(pr PR) {
	if pr.State == "" {
		pr.State = "OPEN"
	}
	if pr.Mergeable == "" {
		pr.Mergeable = "MERGEABLE"
	}
	if pr.HeadRefName == "" {
		pr.HeadRefName = fmt.Sprintf("dependabot/pr-%d", pr.Number)
	}
	if pr.HeadSHA == "" {
		pr.HeadSHA = fmt.Sprintf("pr-%d-head", pr.Number)
	}
	if pr.BaseRefName == "" {
		pr.BaseRefName = "main"
	}
	if pr.Author == "" {
		pr.Author = "app/dependabot"
	}
	pr.Labels = slices.Clone(pr.Labels)
	pr.Checks = slices.Clone(pr.Checks)

	g.mu.Lock()
	defer g.mu.Unlock()
	g.prs[pr.Number] = &pullRequest{PR: pr, pushedAt: time.Now()}
}

// Push moves PR number's head to a new commit sha, pushed now, that runs checks.
func (g *GitHub) Push(number int, sha string, checks []Check) {
	g.mu.Lock()
	defer g.mu.Unlock()
	pr := g.pr(number)
	pr.HeadSHA = sha
	pr.Checks = slices.Clone(checks)
	pr.pushedAt = time.Now()
}

// DependabotRebase brings PR number's branch up to date with its base, as Dependabot does when
// asked: it pushes a new head commit that runs the PR's checks again.
func (g *GitHub) DependabotRebase(number int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pr(number).dependabotRebase()
}

// React adds a reaction with content from user to comment id, which must have been posted.
func (g *GitHub) React(id int64, user, content string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	reactions, ok := g.comments[id]
	if !ok {
		panic(fmt.Sprintf("githubtest: no comment %d", id))
	}
	g.comments[id] = append(reactions, githubcli.Reaction{Content: content, User: user})
}

// Close closes PR number without merging it.
func (g *GitHub) Close(number int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pr(number).State = "CLOSED"
}

// AdvanceBase lands a commit on base, so every open PR into it falls one more commit behind.
func (g *GitHub) AdvanceBase(base string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, pr := range g.prs {
		if pr.State == "OPEN" && pr.BaseRefName == base {
			pr.BehindBy++
		}
	}
}

// AddAlert opens a Dependabot alert on the repository.
func (g *GitHub) AddAlert(alert githubcli.DependabotAlert) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.alerts = append(g.alerts, alert)
}

// AddRun starts run on branch now.
func (g *GitHub) AddRun(branch string, run Run) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.startRun(branch, run)
}

// SetPostMergeCI sets the workflow runs that merging a PR into base starts for the merge commit.
// Their HeadSHA is ignored.
func (g *GitHub) SetPostMergeCI(base string, runs ...Run) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.postMergeCI[base] = slices.Clone(runs)
}

// SetCapabilities sets what ReadMergeCapabilities reports. Until it is called, every merge method
// is enabled for whichever repository is asked about.
func (g *GitHub) SetCapabilities(caps githubcli.MergeCapabilities) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.capabilities = &caps
}

// Fail makes every later call of op that names PR number fail with err; number zero stands for
// every call of op. A nil err clears the failure.
func (g *GitHub) Fail(op Op, number int, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		delete(g.failures, failure{op, number})
		return
	}
	g.failures[failure{op, number}] = err
}

// Hang makes every later call of op block until its context is done, then fail with the
// context's error.
func (g *GitHub) Hang(op Op) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hangs[op] = true
}

// After schedules fn to change the fake's state once d has passed: fn runs just before the first
// call made at or after that time, and may use the fake's methods. Changes due at the same time
// run in the order they were scheduled.
func (g *GitHub) After(d time.Duration, fn func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.changes = append(g.changes, change{due: time.Now().Add(d), fn: fn})
}

// OnView sets fn to run after each ViewPullRequest that succeeds, with the detail it returned,
// so a test can change state in response to what the caller has seen. fn may use the fake's
// methods.
func (g *GitHub) OnView(fn func(githubcli.PRDetail)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.onView = fn
}

// Calls returns the calls received for ops, oldest first, or every call when ops is empty.
func (g *GitHub) Calls(ops ...Op) []Call {
	g.mu.Lock()
	defer g.mu.Unlock()

	var calls []Call
	for _, call := range g.calls {
		if len(ops) == 0 || slices.Contains(ops, call.Op) {
			calls = append(calls, call)
		}
	}
	return calls
}

// begin applies the changes due, records call, and returns the error the call fails with before
// it reaches any state, if any.
func (g *GitHub) begin(ctx context.Context, call Call) error {
	g.applyDue()

	g.mu.Lock()
	g.calls = append(g.calls, call)
	hang := g.hangs[call.Op]
	err, ok := g.failures[failure{call.Op, call.Number}]
	if !ok {
		err = g.failures[failure{call.Op, 0}]
	}
	g.mu.Unlock()

	if hang {
		<-ctx.Done()
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}

// applyDue runs every scheduled change that is due, earliest first, without holding the lock so
// that a change can use the fake's methods.
func (g *GitHub) applyDue() {
	for {
		g.mu.Lock()
		now := time.Now()
		next := -1
		for i, c := range g.changes {
			if !now.Before(c.due) && (next < 0 || c.due.Before(g.changes[next].due)) {
				next = i
			}
		}
		if next < 0 {
			g.mu.Unlock()
			return
		}
		fn := g.changes[next].fn
		g.changes = slices.Delete(g.changes, next, next+1)
		g.mu.Unlock()

		fn()
	}
}

// ListOpenPullRequests lists up to limit open PRs, newest first, as gh pr list does.
func (g *GitHub) ListOpenPullRequests(ctx context.Context, repository repo.Repository, limit int) ([]githubcli.PullRequest, error) {
	if err := g.begin(ctx, Call{Op: OpListPRs, Repo: repository, Limit: limit}); err != nil {
		return nil, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	var listed []githubcli.PullRequest
	for _, pr := range g.prs {
		if pr.State == "OPEN" {
			listed = append(listed, pr.listed())
		}
	}
	slices.SortFunc(listed, func(a, b githubcli.PullRequest) int { return b.Number - a.Number })
	return listed[:min(limit, len(listed))], nil
}

// FirstCommitMessages reports the first commit message of each PR in numbers that has one.
func (g *GitHub) FirstCommitMessages(ctx context.Context, repository repo.Repository, numbers []int) (map[int]string, error) {
	if err := g.begin(ctx, Call{Op: OpFirstCommits, Repo: repository, Numbers: slices.Clone(numbers)}); err != nil {
		return nil, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	messages := make(map[int]string, len(numbers))
	for _, number := range numbers {
		if pr, ok := g.prs[number]; ok && pr.FirstCommitMessage != "" {
			messages[number] = pr.FirstCommitMessage
		}
	}
	return messages, nil
}

// ListOpenDependabotAlerts lists the alerts AddAlert opened.
func (g *GitHub) ListOpenDependabotAlerts(ctx context.Context, repository repo.Repository) ([]githubcli.DependabotAlert, error) {
	if err := g.begin(ctx, Call{Op: OpListAlerts, Repo: repository}); err != nil {
		return nil, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.alerts), nil
}

// ViewPullRequest reports PR number as it stands now.
func (g *GitHub) ViewPullRequest(ctx context.Context, repository repo.Repository, number int) (githubcli.PRDetail, error) {
	if err := g.begin(ctx, Call{Op: OpView, Repo: repository, Number: number}); err != nil {
		return githubcli.PRDetail{}, err
	}

	g.mu.Lock()
	pr, ok := g.prs[number]
	if !ok {
		g.mu.Unlock()
		return githubcli.PRDetail{}, fmt.Errorf("no pull request #%d", number)
	}
	detail := pr.detail(time.Now())
	onView := g.onView
	g.mu.Unlock()

	if onView != nil {
		onView(detail)
	}
	return detail, nil
}

// CheckMergeAllowed passes unless Fail says otherwise.
func (g *GitHub) CheckMergeAllowed(ctx context.Context, repository repo.Repository, number int, method merge.Method) error {
	return g.begin(ctx, Call{Op: OpCheckMergeAllowed, Repo: repository, Number: number, Method: method})
}

// ReadMergeCapabilities reports the capabilities SetCapabilities set, or every merge method.
func (g *GitHub) ReadMergeCapabilities(ctx context.Context, repository repo.Repository) (githubcli.MergeCapabilities, error) {
	if err := g.begin(ctx, Call{Op: OpReadCapabilities, Repo: repository}); err != nil {
		return githubcli.MergeCapabilities{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.capabilities != nil {
		return *g.capabilities, nil
	}
	return githubcli.MergeCapabilities{Repo: repository, Methods: merge.Methods()}, nil
}

// ApprovePullRequest approves PR number.
func (g *GitHub) ApprovePullRequest(ctx context.Context, repository repo.Repository, number int) error {
	if err := g.begin(ctx, Call{Op: OpApprove, Repo: repository, Number: number}); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.prs[number]; !ok {
		return fmt.Errorf("no pull request #%d", number)
	}
	return nil
}

// MergePullRequest merges open PR number, as long as its head is still headSHA when that is set,
// and starts its base branch's post-merge CI for the merge commit pr-<number>-merge.
func (g *GitHub) MergePullRequest(ctx context.Context, repository repo.Repository, number int, admin bool, method merge.Method, headSHA string) error {
	if err := g.begin(ctx, Call{Op: OpMerge, Repo: repository, Number: number, Method: method, Admin: admin, HeadSHA: headSHA}); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	pr, ok := g.prs[number]
	switch {
	case !ok:
		return fmt.Errorf("no pull request #%d", number)
	case pr.State != "OPEN":
		return fmt.Errorf("pull request #%d is %s", number, pr.State)
	case headSHA != "" && headSHA != pr.HeadSHA:
		return fmt.Errorf("pull request #%d head is %s, not %s", number, pr.HeadSHA, headSHA)
	}
	pr.State = "MERGED"
	pr.mergeSHA = fmt.Sprintf("pr-%d-merge", number)
	for _, run := range g.postMergeCI[pr.BaseRefName] {
		run.HeadSHA = pr.mergeSHA
		g.startRun(pr.BaseRefName, run)
	}
	return nil
}

// ListWorkflowRuns lists the workflow runs on branch as they stand now.
func (g *GitHub) ListWorkflowRuns(ctx context.Context, repository repo.Repository, branch string) ([]githubcli.WorkflowRun, error) {
	if err := g.begin(ctx, Call{Op: OpListRuns, Repo: repository, Branch: branch}); err != nil {
		return nil, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	var runs []githubcli.WorkflowRun
	for _, run := range g.runs[branch] {
		listed := githubcli.WorkflowRun{Name: run.Name, Event: run.Event, HeadSHA: run.HeadSHA, Status: "in_progress"}
		if run.Conclusion != "" && !now.Before(run.startedAt.Add(run.After)) {
			listed.Status = "completed"
			listed.Conclusion = run.Conclusion
		}
		runs = append(runs, listed)
	}
	return runs, nil
}

// CommentOnPR posts body on PR number and returns the new comment's ID; comments are numbered from
// 1 in the order they are posted. Dependabot answers "@dependabot rebase" on an open PR as the
// PR's RebaseResponse describes.
func (g *GitHub) CommentOnPR(ctx context.Context, repository repo.Repository, number int, body string) (int64, error) {
	if err := g.begin(ctx, Call{Op: OpComment, Repo: repository, Number: number, Body: body}); err != nil {
		return 0, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	pr, ok := g.prs[number]
	if !ok {
		return 0, fmt.Errorf("no pull request #%d", number)
	}
	id := int64(len(g.comments) + 1)
	g.comments[id] = nil
	if body != dependabotRebaseRequest || pr.State != "OPEN" || pr.RebaseResponse.Ignored {
		return id, nil
	}

	now := time.Now()
	g.changes = append(g.changes,
		change{due: now.Add(pr.RebaseResponse.AckAfter), fn: func() { g.React(id, "dependabot[bot]", "+1") }},
		change{due: now.Add(pr.RebaseResponse.RebaseAfter), fn: func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			if pr.State == "OPEN" {
				pr.dependabotRebase()
			}
		}},
	)
	return id, nil
}

// ListCommentReactions lists the reactions to comment id as they stand now.
func (g *GitHub) ListCommentReactions(ctx context.Context, repository repo.Repository, id int64) ([]githubcli.Reaction, error) {
	if err := g.begin(ctx, Call{Op: OpListReactions, Repo: repository, CommentID: id}); err != nil {
		return nil, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	reactions, ok := g.comments[id]
	if !ok {
		return nil, fmt.Errorf("no comment %d", id)
	}
	return slices.Clone(reactions), nil
}

// CompareBranches reports how far the open PR whose head branch is head is behind base.
func (g *GitHub) CompareBranches(ctx context.Context, repository repo.Repository, base string, head string) (githubcli.BranchComparison, error) {
	if err := g.begin(ctx, Call{Op: OpCompare, Repo: repository, Base: base, Branch: head}); err != nil {
		return githubcli.BranchComparison{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	for _, pr := range g.prs {
		if pr.State == "OPEN" && pr.BaseRefName == base && pr.HeadRefName == head {
			return githubcli.BranchComparison{BehindBy: pr.BehindBy}, nil
		}
	}
	return githubcli.BranchComparison{}, fmt.Errorf("no open pull request from %s into %s", head, base)
}

// pr returns PR number for test setup, which must name a PR the fake holds.
func (g *GitHub) pr(number int) *pullRequest {
	pr, ok := g.prs[number]
	if !ok {
		panic(fmt.Sprintf("githubtest: no pull request #%d", number))
	}
	return pr
}

func (g *GitHub) startRun(branch string, run Run) {
	if run.Event == "" {
		run.Event = "push"
	}
	g.runs[branch] = append(g.runs[branch], startedRun{Run: run, startedAt: time.Now()})
}

func (pr *pullRequest) dependabotRebase() {
	pr.BehindBy = 0
	pr.HeadSHA += "-rebased"
	pr.pushedAt = time.Now()
}

func (pr *pullRequest) listed() githubcli.PullRequest {
	listed := githubcli.PullRequest{
		Number:      pr.Number,
		Title:       pr.Title,
		Body:        pr.Body,
		URL:         pr.URL,
		IsDraft:     pr.Draft,
		Author:      githubcli.PullRequestAuthor{Login: pr.Author},
		HeadRefName: pr.HeadRefName,
		BaseRefName: pr.BaseRefName,
	}
	for _, label := range pr.Labels {
		listed.Labels = append(listed.Labels, githubcli.PullRequestLabel{Name: label})
	}
	return listed
}

func (pr *pullRequest) detail(now time.Time) githubcli.PRDetail {
	detail := githubcli.PRDetail{
		Number:      pr.Number,
		Title:       pr.Title,
		State:       pr.State,
		Mergeable:   pr.Mergeable,
		HeadRefName: pr.HeadRefName,
		HeadRefOid:  pr.HeadSHA,
		BaseRefName: pr.BaseRefName,
		MergeCommit: githubcli.MergeCommit{OID: pr.mergeSHA},
	}
	for _, check := range pr.Checks {
		status := githubcli.StatusCheck{Name: check.Name, Context: check.Context, Status: "in_progress"}
		if check.Conclusion != "" && !now.Before(pr.pushedAt.Add(check.After)) {
			status.Status = "completed"
			status.Conclusion = check.Conclusion
		}
		detail.StatusCheckRollup = append(detail.StatusCheckRollup, status)
	}
	return detail
}
