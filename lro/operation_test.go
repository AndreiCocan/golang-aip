package lro

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func assertStatusError(
	t *testing.T,
	err error,
	wantCode aipstatus.Code,
	wantReason string,
	wantCause error,
	wantDomain string,
) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want code=%s reason=%s cause=%v", wantCode, wantReason, wantCause)
	}
	if got := aipstatus.CodeOf(err); got != wantCode {
		t.Errorf("CodeOf(err) = %s, want %s (err=%v)", got, wantCode, err)
	}
	statusErr, ok := aipstatus.FromError(err)
	if !ok {
		t.Fatalf("FromError(%v) = false, want true", err)
	}
	info := statusErr.ErrorInfo()
	if wantReason != "" && info.Reason != wantReason {
		t.Errorf("ErrorInfo.Reason = %q, want %q", info.Reason, wantReason)
	}
	if wantDomain != "" && info.Domain != wantDomain {
		t.Errorf("ErrorInfo.Domain = %q, want %q", info.Domain, wantDomain)
	}
	if wantCause != nil && !errors.Is(err, wantCause) {
		t.Errorf("errors.Is(%v, %v) = false, want true", err, wantCause)
	}
}

func TestPayloadValidateCloneEqual(t *testing.T) {
	empty := EmptyPayload()
	if empty.TypeURL != EmptyTypeURL || len(empty.Data) != 0 {
		t.Fatalf("EmptyPayload() = %+v, want TypeURL=%q empty Data", empty, EmptyTypeURL)
	}
	if err := empty.Validate(); err != nil {
		t.Fatalf("EmptyPayload().Validate() err = %v", err)
	}

	tests := []struct {
		name    string
		payload *Payload
		wantErr bool
	}{
		{name: "nil", payload: nil, wantErr: true},
		{name: "empty_type_url", payload: &Payload{TypeURL: ""}, wantErr: true},
		{name: "no_slash", payload: &Payload{TypeURL: "google.protobuf.Empty"}, wantErr: true},
		{name: "leading_slash", payload: &Payload{TypeURL: "/Book"}, wantErr: true},
		{name: "trailing_slash", payload: &Payload{TypeURL: "type.googleapis.com/"}, wantErr: true},
		{name: "whitespace", payload: &Payload{TypeURL: "type.googleapis.com/My Book"}, wantErr: true},
		{name: "control_char", payload: &Payload{TypeURL: "type.googleapis.com/Book\n"}, wantErr: true},
		{name: "invalid_utf8", payload: &Payload{TypeURL: "type.googleapis.com/\xff"}, wantErr: true},
		{name: "valid_empty_data", payload: &Payload{TypeURL: "type.googleapis.com/example.Book"}, wantErr: false},
		{name: "valid_with_data", payload: &Payload{TypeURL: "https://example.com/v1/Book", Data: []byte(`{"id":"1"}`)}, wantErr: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.payload.Validate()
			if tc.wantErr {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidPayload, ErrInvalidPayload, DefaultErrorDomain)
				return
			}
			if err != nil {
				t.Errorf("Validate() err = %v, want nil", err)
			}
		})
	}

	orig := &Payload{TypeURL: "example.com/Book", Data: []byte("abc")}
	cloned := orig.Clone()
	if !orig.Equal(cloned) {
		t.Fatalf("orig.Equal(cloned) = false, want true")
	}
	cloned.Data[0] = 'X'
	if !bytes.Equal(orig.Data, []byte("abc")) {
		t.Errorf("Clone() did not defensively copy Data: orig=%q", orig.Data)
	}
	if orig.Equal(cloned) {
		t.Errorf("Equal() = true after mutation, want false")
	}

	var nilPayload *Payload
	if nilPayload.Clone() != nil {
		t.Errorf("nil.Clone() != nil")
	}
	if !nilPayload.Equal(nil) {
		t.Errorf("nil.Equal(nil) = false, want true")
	}
	if nilPayload.Equal(orig) || orig.Equal(nilPayload) {
		t.Errorf("nil.Equal(non-nil) = true, want false")
	}
	if orig.Equal(&Payload{TypeURL: "example.com/Other", Data: []byte("abc")}) {
		t.Errorf("Equal() with different TypeURL = true, want false")
	}
}

func TestValidateAndFormatOperationName(t *testing.T) {
	validateTests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "top_level", input: "operations/op-123"},
		{name: "single_parent", input: "publishers/acme/operations/op-123"},
		{name: "nested_parent", input: "projects/p1/locations/us-east1/operations/op-123"},
		{name: "empty", input: "", wantErr: true},
		{name: "missing_id", input: "operations", wantErr: true},
		{name: "trailing_slash", input: "operations/op-1/", wantErr: true},
		{name: "leading_slash", input: "/operations/op-1", wantErr: true},
		{name: "wrong_collection", input: "publishers/acme/books/book-1", wantErr: true},
		{name: "wildcard_id", input: "operations/-", wantErr: true},
		{name: "wildcard_parent", input: "publishers/-/operations/op-1", wantErr: true},
		{name: "single_segment_parent", input: "publishers/operations/op-1", wantErr: true},
		{name: "full_name", input: "//library.googleapis.com/operations/op-1", wantErr: true},
		{name: "extra_segment_after_id", input: "operations/op-1/sub", wantErr: true},
	}

	for _, tc := range validateTests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateOperationName(tc.input)
			if tc.wantErr {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidOperationName, ErrInvalidOperationName, DefaultErrorDomain)
				return
			}
			if err != nil {
				t.Errorf("ValidateOperationName(%q) err = %v, want nil", tc.input, err)
			}
		})
	}

	formatTests := []struct {
		name    string
		parent  string
		opID    string
		want    string
		wantErr bool
	}{
		{name: "top_level", parent: "", opID: "op-1", want: "operations/op-1"},
		{name: "with_parent", parent: "publishers/acme", opID: "op-1", want: "publishers/acme/operations/op-1"},
		{name: "empty_id", parent: "publishers/acme", opID: "", wantErr: true},
		{name: "slash_in_id", parent: "", opID: "a/operations/b", wantErr: true},
		{name: "wildcard_id", parent: "", opID: "-", wantErr: true},
		{name: "invalid_parent", parent: "publishers", opID: "op-1", wantErr: true},
		{name: "wildcard_parent", parent: "publishers/-", opID: "op-1", wantErr: true},
	}

	for _, tc := range formatTests {
		t.Run("format_"+tc.name, func(t *testing.T) {
			got, err := FormatOperationName(tc.parent, tc.opID)
			if tc.wantErr {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidOperationName, ErrInvalidOperationName, DefaultErrorDomain)
				return
			}
			if err != nil {
				t.Fatalf("FormatOperationName(%q, %q) err = %v", tc.parent, tc.opID, err)
			}
			if got != tc.want {
				t.Errorf("FormatOperationName() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOperationValidateAndHelpers(t *testing.T) {
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	validErr := aipstatus.MustNew(
		aipstatus.CodeInternal,
		"Worker failed.",
		aipstatus.ErrorInfo{Reason: "WORKER_FAILED", Domain: DefaultErrorDomain},
	)
	zeroStatusErr := &aipstatus.Error{}

	tests := []struct {
		name      string
		op        Operation
		wantCause error
	}{
		{
			name: "valid_pending",
			op: Operation{
				Name:       "publishers/acme/operations/op-1",
				Target:     "publishers/acme/books/b1",
				Metadata:   &Payload{TypeURL: "example.com/Meta", Data: []byte("1")},
				CreateTime: base,
				UpdateTime: base,
			},
		},
		{
			name: "valid_done_response",
			op: Operation{
				Name:       "operations/op-1",
				Done:       true,
				Response:   EmptyPayload(),
				CreateTime: base,
				UpdateTime: base.Add(time.Second),
				ExpireTime: base.Add(time.Hour),
			},
		},
		{
			name: "valid_validate_only_empty_name",
			op: Operation{
				Name:       "",
				Done:       true,
				Response:   EmptyPayload(),
				CreateTime: base,
				UpdateTime: base,
			},
		},
		{
			name: "valid_done_error",
			op: Operation{
				Name:       "operations/op-err",
				Done:       true,
				Error:      validErr,
				CreateTime: base,
				UpdateTime: base,
			},
		},
		{
			name: "pending_empty_name",
			op: Operation{
				Done: false,
			},
			wantCause: ErrInvalidOperationName,
		},
		{
			name: "done_error_empty_name",
			op: Operation{
				Done:  true,
				Error: validErr,
			},
			wantCause: ErrInvalidOperationName,
		},
		{
			name: "done_response_invalid_nonempty_name",
			op: Operation{
				Name:     "books/1",
				Done:     true,
				Response: EmptyPayload(),
			},
			wantCause: ErrInvalidOperationName,
		},
		{
			name: "pending_with_response",
			op: Operation{
				Name:     "operations/op-1",
				Done:     false,
				Response: EmptyPayload(),
			},
			wantCause: ErrInvalidOperation,
		},
		{
			name: "pending_with_error",
			op: Operation{
				Name:  "operations/op-1",
				Done:  false,
				Error: validErr,
			},
			wantCause: ErrInvalidOperation,
		},
		{
			name: "done_with_neither",
			op: Operation{
				Name: "operations/op-1",
				Done: true,
			},
			wantCause: ErrInvalidOperation,
		},
		{
			name: "done_with_both",
			op: Operation{
				Name:     "operations/op-1",
				Done:     true,
				Response: EmptyPayload(),
				Error:    validErr,
			},
			wantCause: ErrInvalidOperation,
		},
		{
			name: "done_with_ok_error",
			op: Operation{
				Name:  "operations/op-1",
				Done:  true,
				Error: zeroStatusErr,
			},
			wantCause: ErrInvalidOperation,
		},
		{
			name: "invalid_target",
			op: Operation{
				Name:   "operations/op-1",
				Target: "publishers/-/books/1",
			},
			wantCause: ErrInvalidTarget,
		},
		{
			name: "invalid_metadata",
			op: Operation{
				Name:     "operations/op-1",
				Metadata: &Payload{TypeURL: "bad"},
			},
			wantCause: ErrInvalidPayload,
		},
		{
			name: "invalid_response_payload",
			op: Operation{
				Name:     "operations/op-1",
				Done:     true,
				Response: &Payload{TypeURL: "bad"},
			},
			wantCause: ErrInvalidPayload,
		},
		{
			name: "update_before_create",
			op: Operation{
				Name:       "operations/op-1",
				CreateTime: base,
				UpdateTime: base.Add(-time.Second),
			},
			wantCause: ErrInvalidOperation,
		},
		{
			name: "expire_before_create",
			op: Operation{
				Name:       "operations/op-1",
				CreateTime: base,
				ExpireTime: base.Add(-time.Second),
			},
			wantCause: ErrInvalidOperation,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.op.Validate()
			if tc.wantCause != nil {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, "", tc.wantCause, DefaultErrorDomain)
				return
			}
			if err != nil {
				t.Errorf("Validate() err = %v, want nil", err)
			}
		})
	}

	op := Operation{
		Name:       "publishers/acme/operations/op-1",
		Metadata:   &Payload{TypeURL: "example.com/Meta", Data: []byte("m1")},
		Done:       true,
		Response:   &Payload{TypeURL: "example.com/Resp", Data: []byte("r1")},
		CreateTime: base,
		UpdateTime: base,
		ExpireTime: base.Add(time.Hour),
	}
	if op.Parent() != "publishers/acme" {
		t.Errorf("Parent() = %q, want %q", op.Parent(), "publishers/acme")
	}
	if (Operation{Name: "operations/op-1"}).Parent() != "" {
		t.Errorf("top-level Parent() != empty")
	}
	if (Operation{Name: "invalid"}).Parent() != "" {
		t.Errorf("invalid Parent() != empty")
	}
	if !op.Succeeded() || op.Failed() {
		t.Errorf("Succeeded/Failed = (%v, %v), want (true, false)", op.Succeeded(), op.Failed())
	}
	failed := Operation{Name: "operations/op-2", Done: true, Error: validErr}
	if failed.Succeeded() || !failed.Failed() {
		t.Errorf("failed Succeeded/Failed = (%v, %v), want (false, true)", failed.Succeeded(), failed.Failed())
	}
	if op.IsExpired(base.Add(59 * time.Minute)) {
		t.Errorf("IsExpired(before) = true, want false")
	}
	if !op.IsExpired(base.Add(time.Hour)) {
		t.Errorf("IsExpired(at expiry) = false, want true")
	}
	if (Operation{}).IsExpired(base) {
		t.Errorf("IsExpired(zero ExpireTime) = true, want false")
	}

	cloned := op.Clone()
	if diff := cmp.Diff(op, cloned); diff != "" {
		t.Errorf("Clone() mismatch (-want +got):\n%s", diff)
	}
	cloned.Metadata.Data[0] = 'X'
	cloned.Response.Data[0] = 'Y'
	if string(op.Metadata.Data) != "m1" || string(op.Response.Data) != "r1" {
		t.Errorf("Clone() mutation leaked into original: meta=%q resp=%q", op.Metadata.Data, op.Response.Data)
	}
}

func TestDefaultJSONCodec(t *testing.T) {
	type sampleBook struct {
		Name  string `json:"name"`
		Pages int    `json:"pages"`
	}

	c := jsonCodec{}

	t.Run("named_struct_roundtrip", func(t *testing.T) {
		in := sampleBook{Name: "publishers/acme/books/1", Pages: 42}
		p, err := c.Marshal(in)
		if err != nil {
			t.Fatalf("Marshal() err = %v", err)
		}
		if err := p.Validate(); err != nil {
			t.Fatalf("Payload.Validate() err = %v (TypeURL=%q)", err, p.TypeURL)
		}
		var out sampleBook
		if err := c.Unmarshal(p, &out); err != nil {
			t.Fatalf("Unmarshal() err = %v", err)
		}
		if diff := cmp.Diff(in, out); diff != "" {
			t.Errorf("roundtrip mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("pointer_and_unnamed_types_produce_valid_type_url", func(t *testing.T) {
		cases := []any{
			&sampleBook{Name: "b1"},
			[]string{"a", "b"},
			map[string]int{"x": 1},
			struct{ OK bool }{OK: true},
			"hello",
		}
		for _, v := range cases {
			p, err := c.Marshal(v)
			if err != nil {
				t.Fatalf("Marshal(%T) err = %v", v, err)
			}
			if err := p.Validate(); err != nil {
				t.Errorf("Marshal(%T) produced invalid TypeURL %q: %v", v, p.TypeURL, err)
			}
		}
	})

	t.Run("nil_marshals_to_empty_payload_and_decodes_noop", func(t *testing.T) {
		p, err := c.Marshal(nil)
		if err != nil {
			t.Fatalf("Marshal(nil) err = %v", err)
		}
		if !p.Equal(EmptyPayload()) {
			t.Errorf("Marshal(nil) = %+v, want EmptyPayload", p)
		}
		dst := sampleBook{Name: "untouched"}
		if err := c.Unmarshal(p, &dst); err != nil {
			t.Fatalf("Unmarshal(EmptyPayload) err = %v", err)
		}
		if dst.Name != "untouched" {
			t.Errorf("Unmarshal(EmptyPayload) modified dst: %+v", dst)
		}
	})

	t.Run("payload_passthrough_clones_and_rejects_typed_nil", func(t *testing.T) {
		orig := &Payload{TypeURL: "example.com/Raw", Data: []byte("raw")}
		got, err := c.Marshal(orig)
		if err != nil {
			t.Fatalf("Marshal(*Payload) err = %v", err)
		}
		got.Data[0] = 'X'
		if string(orig.Data) != "raw" {
			t.Errorf("Marshal(*Payload) did not clone Data")
		}
		var typedNil *Payload
		if _, err := c.Marshal(typedNil); err == nil {
			t.Errorf("Marshal(typed-nil *Payload) err = nil, want error")
		}
	})

	t.Run("unmarshal_errors", func(t *testing.T) {
		var out sampleBook
		if err := c.Unmarshal(nil, &out); err == nil {
			t.Errorf("Unmarshal(nil payload) err = nil, want error")
		}
		if err := c.Unmarshal(EmptyPayload(), nil); err == nil {
			t.Errorf("Unmarshal(nil dst) err = nil, want error")
		}
	})
}

func BenchmarkValidateOperationName(b *testing.B) {
	name := "projects/my-project/locations/us-central1/operations/550e8400-e29b-41d4-a716-446655440000"
	b.ReportAllocs()
	for b.Loop() {
		if err := ValidateOperationName(name); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkOperationValidate(b *testing.B) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	op := Operation{
		Name:       "publishers/acme/operations/op-123",
		Target:     "publishers/acme/books/book-456",
		Metadata:   &Payload{TypeURL: "type.googleapis.com/example.Progress", Data: []byte(`{"percent":50}`)},
		Done:       true,
		Response:   &Payload{TypeURL: "type.googleapis.com/example.Book", Data: []byte(`{"name":"publishers/acme/books/book-456"}`)},
		CreateTime: now,
		UpdateTime: now.Add(time.Second),
		ExpireTime: now.Add(DefaultOperationTTL),
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := op.Validate(); err != nil {
			b.Fatal(err)
		}
	}
}
