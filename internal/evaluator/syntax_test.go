package evaluator

import (
	"errors"
	"reflect"
	"testing"
)

func TestValidateSyntax(t *testing.T) {
	testCases := []struct {
		name       string
		expression string
		expected   []SyntaxError
	}{
		{name: "valid condition", expression: `a.b > 10 && c.d == "x"`, expected: []SyntaxError{}},
		{name: "valid with comments", expression: "a.aggs[\"count_x.y\"].value > 3 // comment\n/* c */", expected: []SyntaxError{}},
		{name: "unknown function parses", expression: `unknownFn(1)`, expected: []SyntaxError{}},
		{name: "trailing operator", expression: `a.b > 10 &&`,
			expected: []SyntaxError{{Message: "unexpected EOF while scanning extensions", Line: 1, Column: 12, EndLine: 1, EndColumn: 12}}},
		{name: "single equal", expression: `a.b = 10`,
			expected: []SyntaxError{{Message: `unexpected "=" while scanning operator`, Line: 1, Column: 5, EndLine: 1, EndColumn: 6}}},
		{name: "unclosed parenthesis", expression: `(a.b > 10`,
			expected: []SyntaxError{{Message: `unexpected EOF while scanning parentheses expected ")"`, Line: 1, Column: 10, EndLine: 1, EndColumn: 10}}},
		{name: "unclosed call", expression: `foo(1, 2`,
			expected: []SyntaxError{{Message: `unexpected EOF while scanning arguments expected ")" or ","`, Line: 1, Column: 9, EndLine: 1, EndColumn: 9}}},
		{name: "double operator", expression: `1 +* 2`,
			expected: []SyntaxError{{Message: `unexpected "*" while scanning extensions`, Line: 1, Column: 4, EndLine: 1, EndColumn: 5}}},
		{name: "multiline", expression: "a > 1\n  && b <",
			expected: []SyntaxError{{Message: "unexpected EOF while scanning extensions", Line: 2, Column: 9, EndLine: 2, EndColumn: 9}}},
		{name: "and keyword", expression: `a.b > 1 and true`,
			expected: []SyntaxError{{Message: "unexpected Ident while scanning operator", Line: 1, Column: 9, EndLine: 1, EndColumn: 12}}},
		{name: "invalid regexp", expression: `x =~ "[abc"`,
			expected: []SyntaxError{{Message: "error parsing regexp: missing closing ]: `[abc`", Line: 1, Column: 12, EndLine: 1, EndColumn: 12}}},
		{name: "unknown character", expression: `#a`,
			expected: []SyntaxError{{Message: `unexpected "#" while scanning extensions`, Line: 1, Column: 1, EndLine: 1, EndColumn: 2}}},
		{name: "hexadecimal number", expression: `0x10 > 1`,
			expected: []SyntaxError{{Message: `strconv.ParseFloat: parsing "0x10": invalid syntax`, Line: 1, Column: 1, EndLine: 1, EndColumn: 5}}},
		{name: "single quoted text", expression: `'abc'`,
			expected: []SyntaxError{{Message: "could not parse string: invalid syntax", Line: 1, Column: 1, EndLine: 1, EndColumn: 6}}},
		{name: "operation between constants", expression: `1 - "a"`,
			expected: []SyntaxError{{Message: "invalid operation (float64) - (string)", Line: 1, Column: 8, EndLine: 1, EndColumn: 8}}},
		// Columns count characters: "été" is 3 characters but 5 bytes
		{name: "non-ASCII text", expression: `"été" == x &&`,
			expected: []SyntaxError{{Message: "unexpected EOF while scanning extensions", Line: 1, Column: 14, EndLine: 1, EndColumn: 14}}},
		{name: "non-ASCII identifier", expression: `été > 1 and true`,
			expected: []SyntaxError{{Message: "unexpected Ident while scanning operator", Line: 1, Column: 9, EndLine: 1, EndColumn: 12}}},
		{name: "non-ASCII before the error", expression: `"日本" + x +* 2`,
			expected: []SyntaxError{{Message: `unexpected "*" while scanning extensions`, Line: 1, Column: 11, EndLine: 1, EndColumn: 12}}},
		// The expression is embedded in the gval message: text looking like a position must not be taken for it
		{name: "position-like text in the expression", expression: "x == \"\t:1:2 - 1:3 \" &&",
			expected: []SyntaxError{{Message: "unexpected EOF while scanning extensions", Line: 1, Column: 23, EndLine: 1, EndColumn: 23}}},
		{name: "empty", expression: ``,
			expected: []SyntaxError{{Message: "unexpected EOF while scanning extensions", Line: 1, Column: 1, EndLine: 1, EndColumn: 1}}},
		{name: "blank", expression: ` `,
			expected: []SyntaxError{{Message: "unexpected EOF while scanning extensions", Line: 1, Column: 2, EndLine: 1, EndColumn: 2}}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := ValidateSyntax(tc.expression)
			if !reflect.DeepEqual(got, tc.expected) {
				t.Errorf("ValidateSyntax(%q)\n got %+v\nwant %+v", tc.expression, got, tc.expected)
			}
		})
	}
}

func TestParseSyntaxErrorFallbacks(t *testing.T) {
	// The prefix is not the expected one: the last position of the message is used
	got := ParseSyntaxError("a", errors.New("wrapped: parsing error: x\t:1:1 - 1:2 first\t:3:4 - 5:6 second"))
	expected := SyntaxError{Message: "second", Line: 3, Column: 4, EndLine: 5, EndColumn: 6}
	if got != expected {
		t.Errorf("got %+v, want %+v", got, expected)
	}

	// No position at all: the whole message is kept, with a zero position
	got = ParseSyntaxError("a", errors.New("something else"))
	expected = SyntaxError{Message: "something else"}
	if got != expected {
		t.Errorf("got %+v, want %+v", got, expected)
	}
}
