package lifecycle_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/lifecycle"
)

func Example() {
	// Validate a delete request against the current resource state and return the parsed ETag.
	tag := etag.MustNewStrong("v1")
	decision, err := lifecycle.CheckDelete(
		lifecycle.DeleteRequest{ETag: tag.String()},
		lifecycle.DeleteTarget{ResourceName: "publishers/acme/books/les-miserables", Exists: true, ETag: tag},
	)
	fmt.Println(decision.Action, decision.ETag, err)
	// Output:
	// DELETE "v1" <nil>
}

func ExampleCheckDelete() {
	// Enforce child checks (force), ETag preconditions, and idempotent allow_missing deletes (AIP-135).
	tag := etag.MustNewStrong("v1")

	_, childErr := lifecycle.CheckDelete(
		lifecycle.DeleteRequest{ETag: tag.String(), Force: false},
		lifecycle.DeleteTarget{ResourceName: "publishers/acme", Exists: true, HasChildren: true, ETag: tag},
	)
	fmt.Println("blocked by children:", errors.Is(childErr, lifecycle.ErrHasChildResources), aipstatus.CodeOf(childErr))

	decision, err := lifecycle.CheckDelete(
		lifecycle.DeleteRequest{ETag: tag.String(), Force: true},
		lifecycle.DeleteTarget{ResourceName: "publishers/acme", Exists: true, HasChildren: true, ETag: tag},
		lifecycle.DeleteOptions{RequireETag: true},
	)
	fmt.Println("forced:", decision.Action, decision.ETag, err)

	noop, err := lifecycle.CheckDelete(
		lifecycle.DeleteRequest{AllowMissing: true},
		lifecycle.DeleteTarget{ResourceName: "publishers/acme/books/missing", Exists: false},
		lifecycle.DeleteOptions{RequireETag: true},
	)
	fmt.Println("allow_missing:", noop.Action, noop.IsNoOp(), err)
	// Output:
	// blocked by children: true FAILED_PRECONDITION
	// forced: CASCADE "v1" <nil>
	// allow_missing: NO_OP true <nil>
}

func ExampleCheckSoftDelete() {
	// Run a soft-delete, undelete, and expunge lifecycle with idempotent no-op detection (AIP-164).
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sd, err := lifecycle.ComputeSoftDelete(now, lifecycle.SoftDeleteComputeOptions{GracePeriod: 30 * 24 * time.Hour})
	if err != nil {
		panic(err)
	}

	alreadyDeleted, err := lifecycle.CheckSoftDelete(
		lifecycle.DeleteRequest{AllowMissing: true},
		lifecycle.SoftDeleteTarget{ResourceName: "publishers/acme/books/les-miserables", Exists: true, SoftDelete: sd},
	)
	fmt.Println("already deleted no-op:", alreadyDeleted.IsNoOp(), err)
	fmt.Println("visible default:", lifecycle.ShouldIncludeInList(sd, lifecycle.ListVisibility(false)))
	fmt.Println("visible show_deleted:", lifecycle.ShouldIncludeInList(sd, lifecycle.ListVisibility(true)))

	err = lifecycle.CheckUndelete(
		lifecycle.UndeleteRequest{},
		lifecycle.UndeleteTarget{ResourceName: "publishers/acme/books/les-miserables", Exists: true, SoftDelete: sd},
	)
	fmt.Println("undelete err:", err)

	expungeErr := lifecycle.CheckExpunge(
		lifecycle.ExpungeRequest{ResourceName: "publishers/acme/books/les-miserables", HasExpungePermission: true},
		lifecycle.ExpungeTarget{ResourceName: "publishers/acme/books/les-miserables", Exists: true, State: lifecycle.ExpungeStateSoftDeleted},
	)
	fmt.Println("expunge err:", expungeErr)
	// Output:
	// already deleted no-op: true <nil>
	// visible default: false
	// visible show_deleted: true
	// undelete err: <nil>
	// expunge err: <nil>
}

func ExampleResolveExpiration() {
	// Convert a relative TTL into an absolute expire_time and check expiration status (AIP-214).
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	in, err := lifecycle.FromTTLSeconds(3600)
	if err != nil {
		panic(err)
	}
	exp, err := lifecycle.ResolveExpiration(now, in)
	if err != nil {
		panic(err)
	}
	fmt.Println("expire:", exp.ExpireTime.Format(time.RFC3339))
	fmt.Println("expired before:", exp.IsExpired(now.Add(30*time.Minute)), "remaining:", exp.RemainingTTL(now.Add(30*time.Minute)))
	fmt.Println("expired at:", exp.IsExpired(exp.ExpireTime))
	// Output:
	// expire: 2026-06-01T13:00:00Z
	// expired before: false remaining: 30m0s
	// expired at: true
}

func ExampleExecutePurge() {
	// Purge previews matching resources when Force is false and deletes only when Force is true (AIP-165).
	schema := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "archived", Type: filtering.BoolType()},
	})

	preview := func(_ context.Context, _ lifecycle.PurgePlan) (int32, []string, error) {
		return 3, []string{
			"publishers/acme/books/les-miserables",
			"publishers/acme/books/candide",
			"publishers/acme/books/germinal",
		}, nil
	}
	execute := func(_ context.Context, _ lifecycle.PurgePlan) (int32, error) {
		return 3, nil
	}

	dryPlan, err := lifecycle.PlanPurge(
		lifecycle.PurgeRequest{Parent: "publishers/acme", Filter: "archived = true", Force: false},
		schema,
		lifecycle.PurgeOptions{MaxSampleSize: 2},
	)
	if err != nil {
		panic(err)
	}
	dryRes, err := lifecycle.ExecutePurge(context.Background(), dryPlan, preview, execute)
	if err != nil {
		panic(err)
	}
	fmt.Println("dry run:", dryPlan.IsDryRun(), "count:", dryRes.PurgeCount, "sample:", dryRes.PurgeSample)

	livePlan, err := lifecycle.PlanPurge(
		lifecycle.PurgeRequest{Parent: "publishers/acme", Filter: "archived = true", Force: true},
		schema,
	)
	if err != nil {
		panic(err)
	}
	liveRes, err := lifecycle.ExecutePurge(context.Background(), livePlan, preview, execute)
	if err != nil {
		panic(err)
	}
	fmt.Println("executed:", !livePlan.IsDryRun(), "deleted:", liveRes.PurgeCount)
	// Output:
	// dry run: true count: 3 sample: [publishers/acme/books/les-miserables publishers/acme/books/candide]
	// executed: true deleted: 3
}

func ExampleParseRevisionName() {
	// Parse revision names, validate user aliases and rollbacks, and classify alias deletes (AIP-162).
	ref, err := lifecycle.ParseRevisionName("publishers/acme/books/les-miserables/revisions/latest")
	if err != nil {
		panic(err)
	}
	fmt.Println("parent:", ref.Parent(), "id:", ref.RevisionID(), "latest:", ref.IsLatest())

	aliasTarget, err := lifecycle.ValidateAlias(lifecycle.AliasRequest{
		Name:    "publishers/acme/books/les-miserables/revisions/c7cfa2a8",
		AliasID: "1.0.2",
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("alias target:", aliasTarget.RevisionID())

	rollbackTarget, err := lifecycle.ValidateRollback(
		lifecycle.RollbackRequest{Name: "publishers/acme/books/les-miserables/revisions/1.0.2"},
		lifecycle.RollbackTarget{Exists: true},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println("rollback target:", rollbackTarget.RevisionID())

	action, err := lifecycle.CheckRevisionDelete(
		lifecycle.RevisionDeleteRequest{Name: "publishers/acme/books/les-miserables/revisions/1.0.2"},
		lifecycle.RevisionDeleteTarget{Exists: true, IsAlias: true},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println("delete alias action:", action)
	// Output:
	// parent: publishers/acme/books/les-miserables id: latest latest: true
	// alias target: c7cfa2a8
	// rollback target: 1.0.2
	// delete alias action: ALIAS
}

func ExampleNewStateMachine() {
	// Enforce lifecycle state transitions and classify active, resting, and terminal states (AIP-216).
	type bookState int
	const (
		bookUnspecified bookState = iota
		bookCreating
		bookActive
		bookDeleted
	)

	sm := lifecycle.MustNewStateMachine(
		[]lifecycle.Transition[bookState]{
			{From: bookCreating, To: bookActive},
			{From: bookActive, To: bookDeleted},
		},
		lifecycle.StateMachineOptions[bookState]{
			ActiveStates:   []bookState{bookCreating},
			TerminalStates: []bookState{bookDeleted},
			StateNames: map[bookState]string{
				bookCreating: "CREATING",
				bookActive:   "ACTIVE",
				bookDeleted:  "DELETED",
			},
		},
	)

	fmt.Println("creating->active:", sm.CanTransition(bookCreating, bookActive), "active:", sm.IsActive(bookCreating), "resting:", sm.IsResting(bookActive), "terminal:", sm.IsTerminal(bookDeleted))

	err := sm.ValidateTransition(bookDeleted, bookActive)
	fmt.Println("invalid code:", aipstatus.CodeOf(err), "cause:", errors.Is(err, lifecycle.ErrInvalidStateTransition))
	// Output:
	// creating->active: true active: true resting: true terminal: true
	// invalid code: FAILED_PRECONDITION cause: true
}

func ExampleResolveEffective() {
	// Compute a server-derived effective field value and canonical effective_* field name (AIP-128).
	eff := lifecycle.ResolveEffective("", false, func() string { return "en-US" })
	effName, err := lifecycle.EffectiveFieldName("language_code")
	if err != nil {
		panic(err)
	}
	fmt.Println(effName, "=", eff.Effective, "hasRequested:", eff.HasRequested)
	// Output:
	// effective_language_code = en-US hasRequested: false
}
