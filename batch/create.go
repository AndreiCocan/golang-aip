package batch

import (
	"context"
	"fmt"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

// CreateItem describes a single child resource creation request inside
// [CreateRequest.Requests].
type CreateItem[T any] struct {
	Parent       string
	ResourceID   string
	Resource     T
	ValidateOnly fields.Optional[bool]
}

// CreateRequest describes an atomic batch create request for resources of type T.
type CreateRequest[T any] struct {
	Parent       string
	Requests     []CreateItem[T]
	ValidateOnly fields.Optional[bool]
}

// ResolvedCreateItem holds a validated child create entry with its resolved
// parent and effective ValidateOnly flag.
type ResolvedCreateItem[T any] struct {
	Index        int
	Parent       string
	ParsedParent resourcename.Name
	ResourceID   string
	Resource     T
	ValidateOnly bool
}

// CreatePlan is the validated execution plan produced by [Policy.ValidateCreate].
type CreatePlan[T any] struct {
	Parent       string
	ParsedParent resourcename.Name
	Items        []ResolvedCreateItem[T]
}

// Len returns the number of items in the create plan.
func (c CreatePlan[T]) Len() int {
	return len(c.Items)
}

// AllValidateOnly reports whether the plan is non-empty and every item has
// ValidateOnly set to true.
func (c CreatePlan[T]) AllValidateOnly() bool {
	if len(c.Items) == 0 {
		return false
	}
	for i := range c.Items {
		if !c.Items[i].ValidateOnly {
			return false
		}
	}
	return true
}

type createIDKey struct {
	parent string
	id     string
}

// ValidateCreate validates req against p, resolving child parents (inheriting
// non-wildcard batch parents when omitted), validating client-specified
// resource IDs, rejecting duplicate (parent, resourceID) pairs, and reconciling
// hoisted ValidateOnly flags. Violations return structured [*aipstatus.Error]
// values.
func (p *Policy[T]) ValidateCreate(req CreateRequest[T]) (CreatePlan[T], error) {
	reqField := p.effectiveRequestsField()
	if err := p.validateBatchSize(len(req.Requests), reqField); err != nil {
		return CreatePlan[T]{}, err
	}

	batchParent, err := p.validateBatchParent(req.Parent)
	if err != nil {
		return CreatePlan[T]{}, err
	}

	idField := p.effectiveResourceIDField()
	var seenIDs map[createIDKey]struct{}
	items := make([]ResolvedCreateItem[T], len(req.Requests))

	for i, item := range req.Requests {
		parentField := fmt.Sprintf("%s[%d].parent", reqField, i)
		effParent, effParsed, err := p.resolveCreateItemParent(batchParent, item.Parent, parentField)
		if err != nil {
			return CreatePlan[T]{}, err
		}

		if item.ResourceID != "" {
			resIDField := fmt.Sprintf("%s[%d].%s", reqField, i, idField)
			if err := p.validateResourceID(item.ResourceID, resIDField); err != nil {
				return CreatePlan[T]{}, err
			}
			if seenIDs == nil {
				seenIDs = make(map[createIDKey]struct{}, len(req.Requests))
			}
			key := createIDKey{parent: effParent, id: item.ResourceID}
			if _, dup := seenIDs[key]; dup {
				return CreatePlan[T]{}, p.effectiveErrCfg().newFieldError(
					ReasonDuplicateResourceID,
					ErrDuplicateResourceID,
					resIDField,
					fmt.Sprintf("Duplicate resource ID %q under parent %q.", item.ResourceID, effParent),
					map[string]string{
						"parent":      effParent,
						"resource_id": item.ResourceID,
					},
				)
			}
			seenIDs[key] = struct{}{}
		}

		valOnly, err := ReconcileHoisted(p, "validate_only", i, req.ValidateOnly, item.ValidateOnly)
		if err != nil {
			return CreatePlan[T]{}, err
		}

		items[i] = ResolvedCreateItem[T]{
			Index:        i,
			Parent:       effParent,
			ParsedParent: effParsed,
			ResourceID:   item.ResourceID,
			Resource:     item.Resource,
			ValidateOnly: valOnly.Value(),
		}
	}

	return CreatePlan[T]{
		Parent:       req.Parent,
		ParsedParent: batchParent.parsed,
		Items:        items,
	}, nil
}

func (p *Policy[T]) resolveCreateItemParent(
	batchParent parsedBatchParent,
	childParent string,
	field string,
) (string, resourcename.Name, error) {
	if childParent == "" {
		if batchParent.isWildcard {
			return "", resourcename.Name{}, p.effectiveErrCfg().newFieldError(
				ReasonMissingParent,
				ErrMissingParent,
				field,
				"Child request parent is required when batch parent contains a wildcard.",
				nil,
			)
		}
		if batchParent.raw != "" {
			return batchParent.raw, batchParent.parsed, nil
		}
		if p != nil && (p.allPatternsHaveParent || p.effectiveRequireParent()) {
			return "", resourcename.Name{}, p.effectiveErrCfg().newFieldError(
				ReasonMissingParent,
				ErrMissingParent,
				field,
				"Child request parent is required.",
				nil,
			)
		}
		return "", resourcename.Name{}, nil
	}

	if p != nil && p.isTopLevel {
		return "", resourcename.Name{}, p.effectiveErrCfg().newFieldError(
			ReasonUnexpectedParent,
			ErrUnexpectedParent,
			field,
			"Parent must be empty for a top-level resource.",
			nil,
		)
	}

	parsed, err := p.parseChildCreateParent(childParent, field)
	if err != nil {
		return "", resourcename.Name{}, err
	}
	if err := p.reconcileChildParent(batchParent, childParent, parsed, field); err != nil {
		return "", resourcename.Name{}, err
	}
	return childParent, parsed, nil
}

// Create validates req and invokes create with the validated [CreatePlan].
// When the plan is empty (and p allows empty batches), create is not called
// and an empty slice is returned. The callback must return exactly plan.Len()
// resources (or zero resources when plan.AllValidateOnly() is true); otherwise
// an error wrapping [ErrResultCountMismatch] is returned. Nil ctx or create
// returns an error wrapping [ErrInvalidOption].
func (p *Policy[T]) Create(
	ctx context.Context,
	req CreateRequest[T],
	create func(ctx context.Context, plan CreatePlan[T]) ([]T, error),
) ([]T, error) {
	if err := checkRunArgs(ctx, create == nil, false); err != nil {
		return nil, err
	}
	plan, err := p.ValidateCreate(req)
	if err != nil {
		return nil, err
	}
	if plan.Len() == 0 {
		return []T{}, nil
	}
	res, err := create(ctx, plan)
	if err != nil {
		return nil, err
	}
	if len(res) != len(plan.Items) {
		if plan.AllValidateOnly() && len(res) == 0 {
			return res, nil
		}
		return nil, fmt.Errorf("%w: got %d resources, want %d", ErrResultCountMismatch, len(res), len(plan.Items))
	}
	return res, nil
}
