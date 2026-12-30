package values_test

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/AndreiCocan/golang-aip/values"
)

func Example() {
	// Validate and canonicalize standard resource field values at construction time.
	id, err := values.ParseUUIDv4("550E8400-E29B-41D4-A716-446655440000")
	if err != nil {
		panic(err)
	}
	name, err := values.ParseDisplayName("Les Misérables")
	if err != nil {
		panic(err)
	}
	fmt.Println(id, name)
	// Output:
	// 550e8400-e29b-41d4-a716-446655440000 Les Misérables
}

func ExampleParseUUIDv4() {
	// Normalize UUIDv4 strings to lowercase canonical hyphenated form.
	u, err := values.ParseUUIDv4("550E8400-E29B-41D4-A716-446655440000")
	if err != nil {
		panic(err)
	}
	fmt.Println(u.String())
	// Output:
	// 550e8400-e29b-41d4-a716-446655440000
}

func ExampleParseIPAddress() {
	// Parse IPv4 (with optional leading zeros) and canonicalize IPv6 addresses.
	v4, err := values.ParseIPAddress("001.022.233.040", values.IPOptions{AllowIPv4LeadingZeros: true})
	if err != nil {
		panic(err)
	}
	v6, err := values.ParseIPAddress("2001:0DB8:0::0")
	if err != nil {
		panic(err)
	}
	fmt.Println(v4.String(), v6.String())
	// Output:
	// 1.22.233.40 2001:db8::
}

func ExampleParseDisplayName() {
	// Normalize display names to Unicode NFC and count code points against length limits.
	dn, err := values.ParseDisplayName("Les Mise\u0301rables", values.DisplayNameOptions{NonEmpty: true, MaxLength: 63})
	if err != nil {
		panic(err)
	}
	fmt.Println(dn.String(), dn.CodePointLen())
	// Output:
	// Les Misérables 14
}

func ExampleValidateAnnotations() {
	// Validate Kubernetes-style annotation keys and total size limits.
	err := values.ValidateAnnotations(map[string]string{
		"library.example.com/edition": "first",
	})
	fmt.Println(err)
	// Output:
	// <nil>
}

func ExampleNewRange() {
	// Range represents a half-open interval [start, end), excluding the upper bound.
	r, err := values.NewRange(1, 5, values.RangeOptions{NonEmpty: true})
	if err != nil {
		panic(err)
	}
	fmt.Println(r.Contains(1), r.Contains(4), r.Contains(5))
	// Output:
	// true true false
}

func ExampleNewInclusiveRange() {
	// InclusiveRange represents a closed interval [first, last], including both bounds.
	r, err := values.NewInclusiveRange(1, 5)
	if err != nil {
		panic(err)
	}
	fmt.Println(r.Contains(1), r.Contains(5), r.Contains(6))
	// Output:
	// true true false
}

func ExampleNewInterval() {
	// Interval represents a half-open UTC time range [start, end).
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	end := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	iv, err := values.NewInterval(start, end, values.IntervalOptions{Bounded: true, NonEmpty: true})
	if err != nil {
		panic(err)
	}
	dur, _ := iv.Duration()
	fmt.Println(iv.Contains(start), iv.Contains(end), dur)
	// Output:
	// true false 2h0m0s
}

func ExampleValidateQuantity() {
	// Validate numeric quantities against inclusive lower and upper bounds.
	err := values.ValidateQuantity(42, values.QuantityOptions[int]{Min: 1, Max: 100})
	fmt.Println(err)
	// Output:
	// <nil>
}

func ExampleValidateRepeated() {
	// Validate repeated field length constraints.
	err := values.ValidateRepeated([]string{"classic", "fiction"}, values.RepeatedOptions{NonEmpty: true, MaxItems: 5})
	fmt.Println(err)
	// Output:
	// <nil>
}

func ExampleValidateTimestamp() {
	// Validate timestamps and normalize offsets to UTC.
	ts := time.Date(2026, 6, 15, 12, 0, 0, 0, time.FixedZone("UTC+2", 2*3600))
	err := values.ValidateTimestamp(ts)
	fmt.Println(err, values.NormalizeTimestamp(ts).Format(time.RFC3339))
	// Output:
	// <nil> 2026-06-15T10:00:00Z
}

func ExampleValidateDuration() {
	// Validate non-negative durations against an upper bound.
	err := values.ValidateDuration(30*time.Second, values.DurationOptions{Max: time.Minute})
	fmt.Println(err)
	// Output:
	// <nil>
}

func ExampleNewSecret() {
	// Secret redacts sensitive values in fmt output and serializes as null in JSON.
	s := values.NewSecret("hunter2")
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	fmt.Println(s.String(), string(b))
	// Output:
	// [REDACTED] null
}

func ExampleObfuscate() {
	// Mask sensitive strings while optionally preserving leading or trailing characters.
	fmt.Println(values.Obfuscate("978-0-14-044430-8", values.ObfuscateOptions{KeepSuffix: 4}))
	fmt.Println(values.ObfuscateEmail("editor@library.example.com"))
	// Output:
	// *************30-8
	// e*****@l*************e.com
}
