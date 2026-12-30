package postgres

import (
	"errors"
	"math"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestClauseRebindAndLexer(t *testing.T) {
	cases := []struct {
		name      string
		clause    Clause
		srcOffset int
		dstOffset int
		wantSQL   string
		wantArgs  []any
		wantErr   error
	}{
		{
			name:      "empty",
			srcOffset: 1,
			dstOffset: 5,
			wantSQL:   "",
		},
		{
			name:      "simple_shift",
			clause:    Clause{SQL: `"a" = $1 AND "b" = $2`, Args: []any{"x", 42}},
			srcOffset: 1,
			dstOffset: 4,
			wantSQL:   `"a" = $4 AND "b" = $5`,
			wantArgs:  []any{"x", 42},
		},
		{
			name:      "rebind_from_nonzero",
			clause:    Clause{SQL: `"a" = $3 AND "b" = $4 AND "c" = $3`, Args: []any{"x", "y"}},
			srcOffset: 3,
			dstOffset: 10,
			wantSQL:   `"a" = $10 AND "b" = $11 AND "c" = $10`,
			wantArgs:  []any{"x", "y"},
		},
		{
			name:      "skip_single_quoted_and_escaped",
			clause:    Clause{SQL: `"a" = '$1''$2' AND "b" = E'foo\'$1\\'$2 AND "c" = $1`, Args: []any{"v1", "v2"}},
			srcOffset: 1,
			dstOffset: 3,
			wantSQL:   `"a" = '$1''$2' AND "b" = E'foo\'$1\\'$4 AND "c" = $3`,
			wantArgs:  []any{"v1", "v2"},
		},
		{
			name:      "skip_double_quoted_and_ident_with_dollar",
			clause:    Clause{SQL: `"col$1""$2" = foo$1 AND "x" = $1`, Args: []any{7}},
			srcOffset: 1,
			dstOffset: 5,
			wantSQL:   `"col$1""$2" = foo$1 AND "x" = $5`,
			wantArgs:  []any{7},
		},
		{
			name:      "skip_dollar_quoted_and_tagged",
			clause:    Clause{SQL: `$$$1$$ || $tag$hello $2 world$tag$ || $1`, Args: []any{"ok"}},
			srcOffset: 1,
			dstOffset: 6,
			wantSQL:   `$$$1$$ || $tag$hello $2 world$tag$ || $6`,
			wantArgs:  []any{"ok"},
		},
		{
			name:      "skip_line_and_nested_block_comments",
			clause:    Clause{SQL: "-- $1 comment\n/* outer /* inner $2 */ $3 */ \"a\" = $1", Args: []any{9}},
			srcOffset: 1,
			dstOffset: 2,
			wantSQL:   "-- $1 comment\n/* outer /* inner $2 */ $3 */ \"a\" = $2",
			wantArgs:  []any{9},
		},
		{
			name:      "invalid_src_offset",
			clause:    Clause{SQL: `"a" = $1`, Args: []any{1}},
			srcOffset: 0,
			dstOffset: 1,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "invalid_dst_offset",
			clause:    Clause{SQL: `"a" = $1`, Args: []any{1}},
			srcOffset: 1,
			dstOffset: 0,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "empty_sql_with_args",
			clause:    Clause{Args: []any{1}},
			srcOffset: 1,
			dstOffset: 2,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "zero_placeholder",
			clause:    Clause{SQL: `"a" = $0`, Args: []any{1}},
			srcOffset: 1,
			dstOffset: 2,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "leading_zero_placeholder",
			clause:    Clause{SQL: `"a" = $01`, Args: []any{1}},
			srcOffset: 1,
			dstOffset: 2,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "out_of_range_placeholder",
			clause:    Clause{SQL: `"a" = $2`, Args: []any{1}},
			srcOffset: 1,
			dstOffset: 2,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "unterminated_single_quote",
			clause:    Clause{SQL: `"a" = '$1`, Args: []any{1}},
			srcOffset: 1,
			dstOffset: 2,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "unterminated_escape_quote",
			clause:    Clause{SQL: `"a" = E'abc\`, Args: []any{1}},
			srcOffset: 1,
			dstOffset: 2,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "unterminated_double_quote",
			clause:    Clause{SQL: `"a = $1`, Args: []any{1}},
			srcOffset: 1,
			dstOffset: 2,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "unterminated_block_comment",
			clause:    Clause{SQL: `/* open /* nested */ $1`, Args: []any{1}},
			srcOffset: 1,
			dstOffset: 2,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "unterminated_dollar_quote",
			clause:    Clause{SQL: `$tag$hello`, Args: []any{1}},
			srcOffset: 1,
			dstOffset: 2,
			wantErr:   ErrInvalidClause,
		},
		{
			name:      "overflow_target",
			clause:    Clause{SQL: `"a" = $1 AND "b" = $2`, Args: []any{1, 2}},
			srcOffset: 1,
			dstOffset: math.MaxInt,
			wantErr:   ErrParamOverflow,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.clause.RebindFrom(tc.srcOffset, tc.dstOffset)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("RebindFrom err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("RebindFrom err = %v", err)
			}
			if got.SQL != tc.wantSQL {
				t.Errorf("SQL = %q, want %q", got.SQL, tc.wantSQL)
			}
			if diff := cmp.Diff(tc.wantArgs, got.Args); diff != "" {
				t.Errorf("Args diff (-want +got):\n%s", diff)
			}
		})
	}

	orig := Clause{SQL: `"a" = $1`, Args: []any{"v1"}}
	cloned := orig.Clone()
	cloned.Args[0] = "changed"
	if orig.Args[0] != "v1" {
		t.Errorf("Clone did not decouple Args slice")
	}
	rebound, err := orig.Rebind(5)
	if err != nil || rebound.SQL != `"a" = $5` {
		t.Errorf("Rebind(5) = (%+v, %v)", rebound, err)
	}
}

func TestClauseQuestionHelpers(t *testing.T) {
	t.Run("QuestionSQL_valid_1to1", func(t *testing.T) {
		c := Clause{
			SQL:  `"a" = $1 AND "b" = '$1' AND "c" = $$keep $2$$ AND "d" = $2`,
			Args: []any{"x", "y"},
		}
		got, err := c.QuestionSQL()
		if err != nil {
			t.Fatalf("QuestionSQL err = %v", err)
		}
		want := `"a" = ? AND "b" = '$1' AND "c" = $$keep $2$$ AND "d" = ?`
		if got != want {
			t.Errorf("QuestionSQL = %q, want %q", got, want)
		}
	})

	t.Run("QuestionSQL_empty_and_no_args", func(t *testing.T) {
		if s, err := (Clause{}).QuestionSQL(); err != nil || s != "" {
			t.Errorf("empty QuestionSQL = (%q, %v)", s, err)
		}
		if s, err := (Clause{SQL: `"a" IS NULL`}).QuestionSQL(); err != nil || s != `"a" IS NULL` {
			t.Errorf("no-args QuestionSQL = (%q, %v)", s, err)
		}
	})

	t.Run("QuestionSQL_rejects_non_sequential_or_repeated", func(t *testing.T) {
		bad := []Clause{
			{SQL: `"a" = $1 AND "b" = $1`, Args: []any{"x"}},
			{SQL: `"a" = $2 AND "b" = $1`, Args: []any{"x", "y"}},
			{SQL: `"a" = $1`, Args: []any{"x", "unused"}},
			{Args: []any{"orphan"}},
		}
		for _, c := range bad {
			if _, err := c.QuestionSQL(); !errors.Is(err, ErrInvalidClause) {
				t.Errorf("QuestionSQL(%+v) err = %v, want ErrInvalidClause", c, err)
			}
		}
	})

	t.Run("Question_expands_repeated_and_reordered", func(t *testing.T) {
		c := Clause{
			SQL:  `"a" = $2 AND "b" = $1 AND "c" = $2 AND "d" = '$1'`,
			Args: []any{"first", "second"},
		}
		sqlStr, args, err := c.Question()
		if err != nil {
			t.Fatalf("Question err = %v", err)
		}
		if sqlStr != `"a" = ? AND "b" = ? AND "c" = ? AND "d" = '$1'` {
			t.Errorf("Question SQL = %q", sqlStr)
		}
		if diff := cmp.Diff([]any{"second", "first", "second"}, args); diff != "" {
			t.Errorf("Question args diff (-want +got):\n%s", diff)
		}
	})

	t.Run("QuestionFrom_offset", func(t *testing.T) {
		c := Clause{
			SQL:  `"a" = $5 AND "b" = $4 AND "c" = $5`,
			Args: []any{"four", "five"},
		}
		sqlStr, args, err := c.QuestionFrom(4)
		if err != nil {
			t.Fatalf("QuestionFrom err = %v", err)
		}
		if sqlStr != `"a" = ? AND "b" = ? AND "c" = ?` {
			t.Errorf("QuestionFrom SQL = %q", sqlStr)
		}
		if diff := cmp.Diff([]any{"five", "four", "five"}, args); diff != "" {
			t.Errorf("QuestionFrom args diff (-want +got):\n%s", diff)
		}
		if _, _, err := c.QuestionFrom(0); !errors.Is(err, ErrInvalidClause) {
			t.Errorf("QuestionFrom(0) err = %v, want ErrInvalidClause", err)
		}
	})
}

func BenchmarkClauseRebind(b *testing.B) {
	c := Clause{
		SQL:  `"publisher_id" = $1 AND "category" IN ($2, $3, $4) AND "price" >= $5 AND "title" ILIKE $6 ESCAPE '\'`,
		Args: []any{"p1", "a", "b", "c", 10.5, "%dune%"},
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := c.Rebind(10); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkClauseQuestionSQL(b *testing.B) {
	c := Clause{
		SQL:  `"publisher_id" = $1 AND "category" IN ($2, $3, $4) AND "price" >= $5`,
		Args: []any{"p1", "a", "b", "c", 10.5},
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := c.QuestionSQL(); err != nil {
			b.Fatal(err)
		}
	}
}
