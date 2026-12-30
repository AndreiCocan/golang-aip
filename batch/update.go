package batch

import (
	"context"
	"fmt"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

// UpdateItem describes a single child resource update request inside
// [UpdateRequest.Requests].
type UpdateItem[T any] struct {
	Name         string
	Resource     T
	UpdateMask   fields.Mask
	AllowMissing fields.Optional[bool]
	ETag         string
	ValidateOnly fields.Optional[bool]
}

// UpdateRequest describes an atomic batch update request for resources of type T.
// UpdateMask, AllowMissing, and ValidateOnly act as hoisted defaults reconciled
// against per-item overrides.
type UpdateRequest[T any] struct {
	Parent       string
	Requests     []UpdateItem[T]
	UpdateMask   fields.Mask
	AllowMissing fields.Optional[bool]
	ValidateOnly fields.Optional[bool]
}

// ResolvedUpdateItem holds a validated child update entry with its parsed name,
// resolved parent, and effective UpdateMask, AllowMissing, ETag, and
// ValidateOnly values.
type ResolvedUpdateItem[T any] struct {
	Index        int
	Name         string
	ParsedName   resourcename.Name
	Parent       string
	Resource     T
	UpdateMask   fields.Mask
	AllowMissing bool
	ETag         string
	ValidateOnly bool
}

// UpdatePlan is the validated execution plan produced by [Policy.ValidateUpdate].
type UpdatePlan[T any] struct {
	Parent       string
	ParsedParent resourcename.Name
	Items        []ResolvedUpdateItem[T]
}

// Len returns the number of items in the update plan.
func (u UpdatePlan[T]) Len() int {
	return len(u.Items)
}

// Names returns all target resource names in request order, or nil when the
// plan is empty.
func (u UpdatePlan[T]) Names() []string {
	if len(u.Items) == 0 {
		return nil
	}
	out := make([]string, len(u.Items))
	for i := range u.Items {
		out[i] = u.Items[i].Name
	}
	return out
}

// AllValidateOnly reports whether the plan is non-empty and every item has
// ValidateOnly set to true.
func (u UpdatePlan[T]) AllValidateOnly() bool {
	if len(u.Items) == 0 {
		return false
	}
	for i := range u.Items {
		if !u.Items[i].ValidateOnly {
			return false
		}
	}
	return true
}

// ValidateUpdate validates req against p, enforcing batch size, parent
// matching, duplicate target rejection (unless disabled), ETag UTF-8 validity,
// and hoisted field reconciliation for UpdateMask, AllowMissing, and
// ValidateOnly. Violations return structured [*aipstatus.Error] values.
func (p *Policy[T]) ValidateUpdate(req UpdateRequest[T]) (UpdatePlan[T], error) {
	reqField := p.effectiveRequestsField()
	if err := p.validateBatchSize(len(req.Requests), reqField); err != nil {
		return UpdatePlan[T]{}, err
	}

	batchParent, err := p.validateBatchParent(req.Parent)
	if err != nil {
		return UpdatePlan[T]{}, err
	}

	var seen map[string]struct{}
	if p.RejectsDuplicateTargets() {
		seen = make(map[string]struct{}, len(req.Requests))
	}

	items := make([]ResolvedUpdateItem[T], len(req.Requests))
	for i, item := range req.Requests {
		resolved, err := p.validateUpdateItem(req, batchParent, reqField, i, item, seen)
		if err != nil {
			return UpdatePlan[T]{}, err
		}
		items[i] = resolved
	}

	return UpdatePlan[T]{
		Parent:       req.Parent,
		ParsedParent: batchParent.parsed,
		Items:        items,
	}, nil
}

func (p *Policy[T]) validateUpdateItem(
	req UpdateRequest[T],
	batchParent parsedBatchParent,
	reqField string,
	index int,
	item UpdateItem[T],
	seen map[string]struct{},
) (ResolvedUpdateItem[T], error) {
	nameField := fmt.Sprintf("%s[%d].name", reqField, index)
	parsed, childParent, err := p.parseChildName(item.Name, nameField)
	if err != nil {
		return ResolvedUpdateItem[T]{}, err
	}
	parentParsed, _ := parsed.Parent()
	if err := p.reconcileChildParent(batchParent, childParent, parentParsed, nameField); err != nil {
		return ResolvedUpdateItem[T]{}, err
	}

	if seen != nil {
		if _, dup := seen[item.Name]; dup {
			return ResolvedUpdateItem[T]{}, p.effectiveErrCfg().newFieldError(
				ReasonDuplicateTarget,
				ErrDuplicateTarget,
				nameField,
				fmt.Sprintf("Duplicate target resource %q in batch.", item.Name),
				map[string]string{"resource": item.Name},
			)
		}
		seen[item.Name] = struct{}{}
	}

	if err := p.validateETag(item.ETag, fmt.Sprintf("%s[%d].etag", reqField, index)); err != nil {
		return ResolvedUpdateItem[T]{}, err
	}

	mask, err := p.ReconcileHoistedMask("update_mask", index, req.UpdateMask, item.UpdateMask)
	if err != nil {
		return ResolvedUpdateItem[T]{}, err
	}
	allowMissing, err := ReconcileHoisted(p, "allow_missing", index, req.AllowMissing, item.AllowMissing)
	if err != nil {
		return ResolvedUpdateItem[T]{}, err
	}
	valOnly, err := ReconcileHoisted(p, "validate_only", index, req.ValidateOnly, item.ValidateOnly)
	if err != nil {
		return ResolvedUpdateItem[T]{}, err
	}

	return ResolvedUpdateItem[T]{
		Index:        index,
		Name:         item.Name,
		ParsedName:   parsed,
		Parent:       childParent,
		Resource:     item.Resource,
		UpdateMask:   mask,
		AllowMissing: allowMissing.Value(),
		ETag:         item.ETag,
		ValidateOnly: valOnly.Value(),
	}, nil
}

// Update validates req, invokes update with the validated [UpdatePlan], and
// orders the returned resources to match the request order using nameOf.
// When the plan is empty (and p allows empty batches), update is not called
// and an empty slice is returned. When plan.AllValidateOnly() is true, an empty
// callback result is returned as-is. Nil ctx, update, or nameOf returns an
// error wrapping [ErrInvalidOption]; a missing updated resource returns an
// [*aipstatus.Error] wrapping [ErrResourceNotFound].
func (p *Policy[T]) Update(
	ctx context.Context,
	req UpdateRequest[T],
	update func(ctx context.Context, plan UpdatePlan[T]) ([]T, error),
	nameOf func(T) string,
) ([]T, error) {
	if err := checkRunArgs(ctx, update == nil, nameOf == nil); err != nil {
		return nil, err
	}
	plan, err := p.ValidateUpdate(req)
	if err != nil {
		return nil, err
	}
	if plan.Len() == 0 {
		return []T{}, nil
	}
	res, err := update(ctx, plan)
	if err != nil {
		return nil, err
	}
	if plan.AllValidateOnly() && len(res) == 0 {
		return res, nil
	}
	return p.orderUpdateItems(plan.Items, res, nameOf)
}

func (p *Policy[T]) orderUpdateItems(
	items []ResolvedUpdateItem[T],
	updated []T,
	nameOf func(T) string,
) ([]T, error) {
	if len(updated) == len(items) {
		inOrder := true
		for i := range items {
			if nameOf(updated[i]) != items[i].Name {
				inOrder = false
				break
			}
		}
		if inOrder {
			return updated, nil
		}
	}
	names := make([]string, len(items))
	for i := range items {
		names[i] = items[i].Name
	}
	return p.OrderResults(names, updated, nameOf)
}
