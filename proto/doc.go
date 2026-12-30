// Package aipproto adapts Protocol Buffer messages, well-known types, and
// descriptor annotations to the transport-agnostic core packages in golang-aip.
//
// It provides bidirectional conversions between [aipstatus.Error] and
// google.rpc.Status, resource and resource-reference descriptor extraction and
// registries, field-mask conversion, update resolution and atomic application
// ([ResolveUpdate], [ApplyUpdate], [MergeUpdate]), response pruning
// ([PruneToReadPlan]), reflection-driven [fields.Schema], [filtering.Schema],
// and [ordering.Schema] derivation, field-behavior clearing and field-info
// format validation and normalization, and long-running operation conversions
// and metadata extraction.
//
// All descriptor-derived registries and option values are safe for concurrent
// read access. Message-mutating helpers ([ApplyUpdate], [MergeUpdate],
// [PruneToReadPlan], [ClearOutputOnly], [ClearInputOnly], and
// [NormalizeFieldFormats]) require exclusive access to the target message.
package aipproto
