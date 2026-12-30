package batch

import (
	"context"
	"fmt"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

// GetItem describes a single child read request inside [GetRequest.Requests].
type GetItem struct {
	Name     string
	ReadMask fields.Mask
	View     fields.View
}

// GetRequest describes a batch get request using either a flat slice of
// resource Names or structured child Requests (mutually exclusive). ReadMask
// and View apply to all items when Names is used, or act as hoisted defaults
// reconciled against per-item overrides when Requests is used.
type GetRequest struct {
	Parent   string
	Names    []string
	Requests []GetItem
	ReadMask fields.Mask
	View     fields.View
}

// ResolvedGetItem holds a validated child read target with its resolved parent,
// parsed resource name (when the policy has a pattern or descriptor), and
// effective ReadMask and View.
type ResolvedGetItem struct {
	Index      int
	Name       string
	ParsedName resourcename.Name
	Parent     string
	ReadMask   fields.Mask
	View       fields.View
}

// GetPlan is the validated execution plan produced by [Policy.ValidateGet].
type GetPlan struct {
	Parent       string
	ParsedParent resourcename.Name
	Items        []ResolvedGetItem
}

// Len returns the number of items in the get plan.
func (g GetPlan) Len() int {
	return len(g.Items)
}

// Names returns all target resource names in request order, including
// duplicates, or nil when the plan is empty.
func (g GetPlan) Names() []string {
	if len(g.Items) == 0 {
		return nil
	}
	out := make([]string, len(g.Items))
	for i, item := range g.Items {
		out[i] = item.Name
	}
	return out
}

// UniqueNames returns the distinct target resource names in first-seen order,
// or nil when the plan is empty. Storage backends can use this to deduplicate
// database lookups while [Policy.Get] restores full request multiplicity.
func (g GetPlan) UniqueNames() []string {
	if len(g.Items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(g.Items))
	out := make([]string, 0, len(g.Items))
	for _, item := range g.Items {
		if _, exists := seen[item.Name]; exists {
			continue
		}
		seen[item.Name] = struct{}{}
		out = append(out, item.Name)
	}
	return out
}

// ValidateGet validates req against p and returns a [GetPlan].
// Specifying both non-empty Names and non-empty Requests returns an error
// wrapping [ErrInvalidOption]. Batch size, parent, resource name, and hoisted
// mask or view violations return structured [*aipstatus.Error] values.
func (p *Policy[T]) ValidateGet(req GetRequest) (GetPlan, error) {
	if len(req.Names) > 0 && len(req.Requests) > 0 {
		return GetPlan{}, fmt.Errorf("%w: GetRequest cannot specify both Names and Requests", ErrInvalidOption)
	}
	if len(req.Requests) > 0 {
		return p.validateGetItems(req)
	}
	return p.validateGetNames(req)
}

func (p *Policy[T]) validateGetNames(req GetRequest) (GetPlan, error) {
	namesField := p.effectiveNamesField()
	if err := p.validateBatchSize(len(req.Names), namesField); err != nil {
		return GetPlan{}, err
	}

	batchParent, err := p.validateBatchParent(req.Parent)
	if err != nil {
		return GetPlan{}, err
	}

	items := make([]ResolvedGetItem, len(req.Names))
	for i, name := range req.Names {
		fieldPath := fmt.Sprintf("%s[%d]", namesField, i)
		parsed, childParent, err := p.parseChildName(name, fieldPath)
		if err != nil {
			return GetPlan{}, err
		}
		parentParsed, _ := parsed.Parent()
		if err := p.reconcileChildParent(batchParent, childParent, parentParsed, fieldPath); err != nil {
			return GetPlan{}, err
		}
		items[i] = ResolvedGetItem{
			Index:      i,
			Name:       name,
			ParsedName: parsed,
			Parent:     childParent,
			ReadMask:   req.ReadMask,
			View:       req.View,
		}
	}

	return GetPlan{
		Parent:       req.Parent,
		ParsedParent: batchParent.parsed,
		Items:        items,
	}, nil
}

func (p *Policy[T]) validateGetItems(req GetRequest) (GetPlan, error) {
	reqField := p.effectiveRequestsField()
	if err := p.validateBatchSize(len(req.Requests), reqField); err != nil {
		return GetPlan{}, err
	}

	batchParent, err := p.validateBatchParent(req.Parent)
	if err != nil {
		return GetPlan{}, err
	}

	items := make([]ResolvedGetItem, len(req.Requests))
	for i, item := range req.Requests {
		nameField := fmt.Sprintf("%s[%d].name", reqField, i)
		parsed, childParent, err := p.parseChildName(item.Name, nameField)
		if err != nil {
			return GetPlan{}, err
		}
		parentParsed, _ := parsed.Parent()
		if err := p.reconcileChildParent(batchParent, childParent, parentParsed, nameField); err != nil {
			return GetPlan{}, err
		}
		mask, err := p.ReconcileHoistedMask("read_mask", i, req.ReadMask, item.ReadMask)
		if err != nil {
			return GetPlan{}, err
		}
		view, err := p.ReconcileHoistedView("view", i, req.View, item.View)
		if err != nil {
			return GetPlan{}, err
		}
		items[i] = ResolvedGetItem{
			Index:      i,
			Name:       item.Name,
			ParsedName: parsed,
			Parent:     childParent,
			ReadMask:   mask,
			View:       view,
		}
	}

	return GetPlan{
		Parent:       req.Parent,
		ParsedParent: batchParent.parsed,
		Items:        items,
	}, nil
}

// Get validates req, invokes fetch with the validated [GetPlan], and orders
// the returned resources to match the request order and multiplicity using
// nameOf. When the validated plan is empty (and p allows empty batches), fetch
// is not called and an empty slice is returned. Nil ctx, fetch, or nameOf
// returns an error wrapping [ErrInvalidOption]; a missing resource in fetch's
// output returns an [*aipstatus.Error] wrapping [ErrResourceNotFound].
func (p *Policy[T]) Get(
	ctx context.Context,
	req GetRequest,
	fetch func(ctx context.Context, plan GetPlan) ([]T, error),
	nameOf func(T) string,
) ([]T, error) {
	if err := checkRunArgs(ctx, fetch == nil, nameOf == nil); err != nil {
		return nil, err
	}
	plan, err := p.ValidateGet(req)
	if err != nil {
		return nil, err
	}
	if plan.Len() == 0 {
		return []T{}, nil
	}
	fetched, err := fetch(ctx, plan)
	if err != nil {
		return nil, err
	}
	return p.orderGetItems(plan.Items, fetched, nameOf)
}

func checkRunArgs(ctx context.Context, nilExec, nilNameOf bool) error {
	if ctx == nil {
		return fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if nilExec {
		return fmt.Errorf("%w: callback function must not be nil", ErrInvalidOption)
	}
	if nilNameOf {
		return fmt.Errorf("%w: nameOf function must not be nil", ErrInvalidOption)
	}
	return ctx.Err()
}

func (p *Policy[T]) orderGetItems(
	items []ResolvedGetItem,
	fetched []T,
	nameOf func(T) string,
) ([]T, error) {
	if len(fetched) == len(items) {
		inOrder := true
		for i := range items {
			if nameOf(fetched[i]) != items[i].Name {
				inOrder = false
				break
			}
		}
		if inOrder {
			return fetched, nil
		}
	}
	names := make([]string, len(items))
	for i := range items {
		names[i] = items[i].Name
	}
	return p.OrderResults(names, fetched, nameOf)
}
