package pagination_test

import (
	"errors"
	"fmt"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/pagination"
)

func Example() {
	// Parse an AIP-158 list request and build a page from PageSize+1 fetched rows.
	pager := pagination.MustNewPager(
		pagination.MustNewAESGCM(make([]byte, 32)),
		pagination.PagerConfig{DefaultPageSize: 2, MaxPageSize: 10, DisableExpiry: true},
	)

	res, err := pager.Parse(pagination.Request{PageSize: 2})
	if err != nil {
		panic(err)
	}

	page, err := pagination.BuildPage(
		pager,
		res,
		[]string{"les-miserables", "candide", "germinal"},
		func(id string) (pagination.Cursor, error) {
			kv, err := pagination.KeyFrom(id)
			if err != nil {
				return pagination.Cursor{}, err
			}
			return pagination.Cursor{Keys: []pagination.KeyValue{kv}}, nil
		},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println("items:", page.Items, "has next:", page.NextPageToken != "")
	// Output:
	// items: [les-miserables candide] has next: true
}

func ExampleKeyFrom() {
	// Convert Go primitives, time.Time, []byte, or nil pointers into typed cursor keys.
	kv, err := pagination.KeyFrom("les-miserables")
	if err != nil {
		panic(err)
	}
	s, _ := kv.AsString()
	fmt.Println(kv.Kind(), s)

	var nilRating *int64
	nullKV, err := pagination.KeyFrom(nilRating)
	if err != nil {
		panic(err)
	}
	fmt.Println(nullKV.Kind(), nullKV.IsNull())
	// Output:
	// STRING les-miserables
	// NULL true
}

func ExamplePager_Parse_fingerprint() {
	// Resolved retains the request Fingerprint so EncodeNext rebinds it automatically.
	pager := pagination.MustNewPager(
		pagination.MustNewAESGCM(make([]byte, 32)),
		pagination.PagerConfig{DefaultPageSize: 25, MaxPageSize: 100, DisableExpiry: true},
	)

	fp := pagination.NewFingerprint("publishers/acme", "create_time desc")
	first, err := pager.Parse(pagination.Request{PageSize: 0}, pagination.TokenOptions{Fingerprint: fp})
	if err != nil {
		panic(err)
	}

	token, err := pager.EncodeNext(first, pagination.Cursor{
		Keys: []pagination.KeyValue{pagination.StringKey("les-miserables")},
	})
	if err != nil {
		panic(err)
	}

	second, err := pager.Parse(pagination.Request{PageSize: 10, PageToken: token}, pagination.TokenOptions{Fingerprint: fp})
	if err != nil {
		panic(err)
	}
	lastID, _ := second.Cursor.Keys[0].AsString()
	fmt.Println("resumed after:", lastID)

	// Reusing a token with a different filter or parent fails with INVALID_ARGUMENT.
	otherFP := pagination.NewFingerprint("publishers/hachette", "create_time desc")
	_, err = pager.Parse(pagination.Request{PageToken: token}, pagination.TokenOptions{Fingerprint: otherFP})
	fmt.Println("mismatch:", errors.Is(err, pagination.ErrFingerprintMismatch), aipstatus.CodeOf(err))
	// Output:
	// resumed after: les-miserables
	// mismatch: true INVALID_ARGUMENT
}

func ExampleNewAESGCM_keyRotation() {
	// Pass retired keys as fallbackKeys so tokens signed with older keys keep decoding.
	oldKey := make([]byte, 32)
	newKey := make([]byte, 32)
	newKey[0] = 1

	oldPager := pagination.MustNewPager(
		pagination.MustNewAESGCM(oldKey),
		pagination.PagerConfig{DisableExpiry: true},
	)
	token, err := oldPager.Encode(pagination.Cursor{
		Keys: []pagination.KeyValue{pagination.StringKey("les-miserables")},
	})
	if err != nil {
		panic(err)
	}

	rotatedPager := pagination.MustNewPager(
		pagination.MustNewAESGCM(newKey, oldKey),
		pagination.PagerConfig{DisableExpiry: true},
	)
	res, err := rotatedPager.Parse(pagination.Request{PageToken: token})
	if err != nil {
		panic(err)
	}
	id, _ := res.Cursor.Keys[0].AsString()
	fmt.Println("decoded after rotation:", id)
	// Output:
	// decoded after rotation: les-miserables
}

func ExamplePager_Parse_expiry() {
	// Tokens carry an expiry timestamp checked against the configured Clock.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	pager := pagination.MustNewPager(
		pagination.MustNewAESGCM(make([]byte, 32)),
		pagination.PagerConfig{
			TTL:   time.Hour,
			Clock: func() time.Time { return now },
		},
	)

	token, err := pager.Encode(pagination.Cursor{
		Keys: []pagination.KeyValue{pagination.StringKey("les-miserables")},
	})
	if err != nil {
		panic(err)
	}

	now = now.Add(2 * time.Hour)
	_, err = pager.Parse(pagination.Request{PageToken: token})
	fmt.Println("expired:", errors.Is(err, pagination.ErrTokenExpired), aipstatus.CodeOf(err))
	// Output:
	// expired: true INVALID_ARGUMENT
}

func ExamplePager_EncodeDegradedSkip() {
	// Opt in to skip and issue a degraded skip token when skipping more rows than one query budget.
	pager := pagination.MustNewPager(
		pagination.MustNewAESGCM(make([]byte, 32)),
		pagination.PagerConfig{AllowSkip: true, MaxSkip: 1000, DisableExpiry: true},
	)

	res, err := pager.Parse(pagination.Request{PageSize: 10, Skip: 250})
	if err != nil {
		panic(err)
	}
	fmt.Println("initial skip:", res.Skip)

	// Assume the backend advanced 100 rows and returns an empty page with 150 rows left to skip.
	degradedToken, err := pager.EncodeDegradedSkip(
		pagination.Cursor{Keys: []pagination.KeyValue{pagination.StringKey("book-100")}},
		150,
	)
	if err != nil {
		panic(err)
	}

	next, err := pager.Parse(pagination.Request{PageSize: 10, PageToken: degradedToken})
	if err != nil {
		panic(err)
	}
	fmt.Println("remaining skip:", next.Skip)
	// Output:
	// initial skip: 250
	// remaining skip: 150
}

func ExampleSlicePage() {
	// Iterate through all pages of an in-memory slice using HMAC-SHA256 authenticated tokens.
	pager := pagination.MustNewPager(
		pagination.MustNewHMACSHA256(make([]byte, 32)),
		pagination.PagerConfig{DefaultPageSize: 2, MaxPageSize: 10, DisableExpiry: true},
	)

	books := []string{"les-miserables", "candide", "germinal", "madame-bovary", "bel-ami"}
	var token string
	for {
		page, err := pagination.SlicePage(pager, books, pagination.Request{PageSize: 2, PageToken: token})
		if err != nil {
			panic(err)
		}
		fmt.Println(page.Items)
		if page.NextPageToken == "" {
			break
		}
		token = page.NextPageToken
	}
	// Output:
	// [les-miserables candide]
	// [germinal madame-bovary]
	// [bel-ami]
}
