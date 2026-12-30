package batch

import (
	"context"
	"fmt"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

// DeleteItem describes a single child resource delete request inside
// [DeleteRequest.Requests].
type DeleteItem struct {
	Name         string
	ETag         string
	Force        fields.Optional[bool]
	AllowMissing fields.Optional[bool]
	ValidateOnly fields.Optional[bool]
}

// DeleteRequest describes an atomic batch delete or soft-delete request using
// either a flat slice of resource Names or structured child Requests (mutually
// exclusive). Force, AllowMissing, and ValidateOnly apply to all items when
// Names is used, or act as hoisted defaults reconciled against per-item
// overrides when Requests is used.
type DeleteRequest struct {
	Parent       string
	Names        []string
	Requests     []DeleteItem
	Force        fields.Optional[bool]
	AllowMissing fields.Optional[bool]
	ValidateOnly fields.Optional[bool]
}

// ResolvedDeleteItem holds a validated child delete target with its parsed
// name, resolved parent, ETag, and effective Force, AllowMissing, and
// ValidateOnly flags.
type ResolvedDeleteItem struct {
	Index        int
	Name         string
	ParsedName   resourcename.Name
	Parent       string
	ETag         string
	Force        bool
	AllowMissing bool
	ValidateOnly bool
}

// DeletePlan is the validated execution plan produced by [Policy.ValidateDelete].
type DeletePlan struct {
	Parent       string
	ParsedParent resourcename.Name
	Items        []ResolvedDeleteItem
}

// Len returns the number of items in the delete plan.
func (d DeletePlan) Len() int {
	return len(d.Items)
}

// Names returns all target resource names in request order, or nil when the
// plan is empty.
func (d DeletePlan) Names() []string {
	if len(d.Items) == 0 {
		return nil
	}
	out := make([]string, len(d.Items))
	for i := range d.Items {
		out[i] = d.Items[i].Name
	}
	return out
}

// AllValidateOnly reports whether the plan is non-empty and every item has
// ValidateOnly set to true.
func (d DeletePlan) AllValidateOnly() bool {
	if len(d.Items) == 0 {
		return false
	}
	for i := range d.Items {
		if !d.Items[i].ValidateOnly {
			return false
		}
	}
	return true
}

// RejectFilter rejects any non-empty filter expression on a batch delete
// request with an [*aipstatus.Error] having code [aipstatus.CodeInvalidArgument]
// and cause [ErrFilterNotAllowed]. Returns nil when filter is empty.
func (p *Policy[T]) RejectFilter(filter string) error {
	if filter == "" {
		return nil
	}
	return p.effectiveErrCfg().newFieldError(
		ReasonFilterNotAllowed,
		ErrFilterNotAllowed,
		"filter",
		"Filter-based matching is not allowed in batch delete requests.",
		nil,
	)
}

// ValidateDelete validates req against p and returns a [DeletePlan].
// Specifying both non-empty Names and non-empty Requests returns an error
// wrapping [ErrInvalidOption]. Batch size, parent, resource name, duplicate
// target, ETag, and hoisted flag violations return structured [*aipstatus.Error]
// values.
func (p *Policy[T]) ValidateDelete(req DeleteRequest) (DeletePlan, error) {
	if len(req.Names) > 0 && len(req.Requests) > 0 {
		return DeletePlan{}, fmt.Errorf("%w: DeleteRequest cannot specify both Names and Requests", ErrInvalidOption)
	}
	if len(req.Requests) > 0 {
		return p.validateDeleteItems(req)
	}
	return p.validateDeleteNames(req)
}

func (p *Policy[T]) validateDeleteNames(req DeleteRequest) (DeletePlan, error) {
	namesField := p.effectiveNamesField()
	if err := p.validateBatchSize(len(req.Names), namesField); err != nil {
		return DeletePlan{}, err
	}

	batchParent, err := p.validateBatchParent(req.Parent)
	if err != nil {
		return DeletePlan{}, err
	}

	var seen map[string]struct{}
	if p.RejectsDuplicateTargets() {
		seen = make(map[string]struct{}, len(req.Names))
	}

	items := make([]ResolvedDeleteItem, len(req.Names))
	for i, name := range req.Names {
		fieldPath := fmt.Sprintf("%s[%d]", namesField, i)
		parsed, childParent, err := p.parseChildName(name, fieldPath)
		if err != nil {
			return DeletePlan{}, err
		}
		parentParsed, _ := parsed.Parent()
		if err := p.reconcileChildParent(batchParent, childParent, parentParsed, fieldPath); err != nil {
			return DeletePlan{}, err
		}
		if seen != nil {
			if _, dup := seen[name]; dup {
				return DeletePlan{}, p.effectiveErrCfg().newFieldError(
					ReasonDuplicateTarget,
					ErrDuplicateTarget,
					fieldPath,
					fmt.Sprintf("Duplicate target resource %q in batch.", name),
					map[string]string{"resource": name},
				)
			}
			seen[name] = struct{}{}
		}
		items[i] = ResolvedDeleteItem{
			Index:        i,
			Name:         name,
			ParsedName:   parsed,
			Parent:       childParent,
			Force:        req.Force.Value(),
			AllowMissing: req.AllowMissing.Value(),
			ValidateOnly: req.ValidateOnly.Value(),
		}
	}

	return DeletePlan{
		Parent:       req.Parent,
		ParsedParent: batchParent.parsed,
		Items:        items,
	}, nil
}

func (p *Policy[T]) validateDeleteItems(req DeleteRequest) (DeletePlan, error) {
	reqField := p.effectiveRequestsField()
	if err := p.validateBatchSize(len(req.Requests), reqField); err != nil {
		return DeletePlan{}, err
	}

	batchParent, err := p.validateBatchParent(req.Parent)
	if err != nil {
		return DeletePlan{}, err
	}

	var seen map[string]struct{}
	if p.RejectsDuplicateTargets() {
		seen = make(map[string]struct{}, len(req.Requests))
	}

	items := make([]ResolvedDeleteItem, len(req.Requests))
	for i, item := range req.Requests {
		resolved, err := p.validateDeleteItem(req, batchParent, reqField, i, item, seen)
		if err != nil {
			return DeletePlan{}, err
		}
		items[i] = resolved
	}

	return DeletePlan{
		Parent:       req.Parent,
		ParsedParent: batchParent.parsed,
		Items:        items,
	}, nil
}

func (p *Policy[T]) validateDeleteItem(
	req DeleteRequest,
	batchParent parsedBatchParent,
	reqField string,
	index int,
	item DeleteItem,
	seen map[string]struct{},
) (ResolvedDeleteItem, error) {
	nameField := fmt.Sprintf("%s[%d].name", reqField, index)
	parsed, childParent, err := p.parseChildName(item.Name, nameField)
	if err != nil {
		return ResolvedDeleteItem{}, err
	}
	parentParsed, _ := parsed.Parent()
	if err := p.reconcileChildParent(batchParent, childParent, parentParsed, nameField); err != nil {
		return ResolvedDeleteItem{}, err
	}

	if seen != nil {
		if _, dup := seen[item.Name]; dup {
			return ResolvedDeleteItem{}, p.effectiveErrCfg().newFieldError(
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
		return ResolvedDeleteItem{}, err
	}

	force, err := ReconcileHoisted(p, "force", index, req.Force, item.Force)
	if err != nil {
		return ResolvedDeleteItem{}, err
	}
	allowMissing, err := ReconcileHoisted(p, "allow_missing", index, req.AllowMissing, item.AllowMissing)
	if err != nil {
		return ResolvedDeleteItem{}, err
	}
	valOnly, err := ReconcileHoisted(p, "validate_only", index, req.ValidateOnly, item.ValidateOnly)
	if err != nil {
		return ResolvedDeleteItem{}, err
	}

	return ResolvedDeleteItem{
		Index:        index,
		Name:         item.Name,
		ParsedName:   parsed,
		Parent:       childParent,
		ETag:         item.ETag,
		Force:        force.Value(),
		AllowMissing: allowMissing.Value(),
		ValidateOnly: valOnly.Value(),
	}, nil
}

// Delete validates req and invokes del with the validated [DeletePlan].
// When the plan is empty (and p allows empty batches), del is not called and
// nil is returned. Nil ctx or del returns an error wrapping [ErrInvalidOption].
func (p *Policy[T]) Delete(
	ctx context.Context,
	req DeleteRequest,
	del func(ctx context.Context, plan DeletePlan) error,
) error {
	if err := checkRunArgs(ctx, del == nil, false); err != nil {
		return err
	}
	plan, err := p.ValidateDelete(req)
	if err != nil {
		return err
	}
	if plan.Len() == 0 {
		return nil
	}
	return del(ctx, plan)
}

// SoftDelete validates req, invokes del with the validated [DeletePlan], and
// orders the soft-deleted resources to match the request order using nameOf.
// Items with AllowMissing set to true may be omitted from del's output; any
// other missing item returns an [*aipstatus.Error] wrapping
// [ErrResourceNotFound]. When plan.AllValidateOnly() is true, an empty callback
// result is returned as-is. Nil ctx, del, or nameOf returns an error wrapping
// [ErrInvalidOption].
func (p *Policy[T]) SoftDelete(
	ctx context.Context,
	req DeleteRequest,
	del func(ctx context.Context, plan DeletePlan) ([]T, error),
	nameOf func(T) string,
) ([]T, error) {
	if err := checkRunArgs(ctx, del == nil, nameOf == nil); err != nil {
		return nil, err
	}
	plan, err := p.ValidateDelete(req)
	if err != nil {
		return nil, err
	}
	if plan.Len() == 0 {
		return []T{}, nil
	}
	res, err := del(ctx, plan)
	if err != nil {
		return nil, err
	}
	if plan.AllValidateOnly() && len(res) == 0 {
		return res, nil
	}
	return p.orderSoftDeleteResults(plan.Items, res, nameOf)
}

func (p *Policy[T]) orderSoftDeleteResults(
	items []ResolvedDeleteItem,
	deleted []T,
	nameOf func(T) string,
) ([]T, error) {
	if len(deleted) == len(items) {
		inOrder := true
		for i := range items {
			if nameOf(deleted[i]) != items[i].Name {
				inOrder = false
				break
			}
		}
		if inOrder {
			return deleted, nil
		}
	}

	byName := make(map[string]T, len(deleted))
	for _, res := range deleted {
		name := nameOf(res)
		if _, exists := byName[name]; !exists {
			byName[name] = res
		}
	}

	ordered := make([]T, 0, len(deleted))
	errCfg := p.effectiveErrCfg()
	resType := p.resourceTypeString()
	for _, item := range items {
		res, ok := byName[item.Name]
		if !ok {
			if item.AllowMissing {
				continue
			}
			return nil, errCfg.newNotFoundError(resType, item.Name)
		}
		ordered = append(ordered, res)
	}
	return ordered, nil
}
