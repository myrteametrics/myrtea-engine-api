package evaluator

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/myrteametrics/myrtea-sdk/v5/ruleeng"
)

// SyntaxError is a parse error of an expression, located in the expression text.
//
// Lines and columns are 1-based, as gval reports them. Columns count characters (Unicode code points,
// a tab counts as one), not bytes. Line and Column locate the start of the last token read by the parser,
// EndLine and EndColumn the position just after it; both are equal when the parser stopped at the end of the input.
// All four are 0 when the position could not be read from the gval message.
type SyntaxError struct {
	Message   string `json:"message"`
	Line      int    `json:"line"`
	Column    int    `json:"column"`
	EndLine   int    `json:"endLine"`
	EndColumn int    `json:"endColumn"`
}

// SyntaxValidationRequest is the body of a syntax validation request
type SyntaxValidationRequest struct {
	// Expression is the gval expression to parse
	Expression *string `json:"expression"`
}

// SyntaxValidationResult is the result of a syntax validation
type SyntaxValidationResult struct {
	Valid  bool          `json:"valid"`
	Errors []SyntaxError `json:"errors"`
}

// gval formats a parse error as "parsing error: <expression>\t[:<line>:<column>] - <line>:<column> <message>":
// the scanner file name is the expression followed by a tab, and the start position is omitted while no token was read.
const gvalParsingErrorPrefix = "parsing error: "

var (
	// gvalPositionAfterPrefix reads the position once the known "parsing error: <expression>\t" prefix is removed
	gvalPositionAfterPrefix = regexp.MustCompile(`^(?::(\d+):(\d+))? - (\d+):(\d+) `)
	// gvalPositionAnywhere finds a position when the prefix is not the expected one
	gvalPositionAnywhere = regexp.MustCompile(`\t(?::(\d+):(\d+))? - (\d+):(\d+) `)
)

// ValidateSyntax parses an expression with the evaluation language, without evaluating it,
// exactly as the rule validation does (ruleeng.ValidateExpressionSyntax).
// It returns no error when the expression parses.
//
// Parsing does not resolve variables nor call functions, so unknown variables, unknown functions and wrong
// argument counts are not reported. Operations between constants are computed while parsing, so `1 - "a"`
// is reported. An empty or blank expression is reported as invalid, as the engine cannot evaluate it.
func ValidateSyntax(expr string) []SyntaxError {
	err := ruleeng.ValidateExpressionSyntax(expr)
	if err == nil {
		return []SyntaxError{}
	}
	if unwrapped := errors.Unwrap(err); unwrapped != nil {
		err = unwrapped
	}
	return []SyntaxError{ParseSyntaxError(expr, err)}
}

// ParseSyntaxError extracts the message and the position of a gval parse error of expr.
// The gval message embeds the whole expression, which may itself contain text looking like a position,
// so the known prefix is removed first; otherwise the last position found in the message is used.
func ParseSyntaxError(expr string, err error) SyntaxError {
	message := err.Error()

	if rest, found := strings.CutPrefix(message, gvalParsingErrorPrefix+expr+"\t"); found {
		if match := gvalPositionAfterPrefix.FindStringSubmatchIndex(rest); match != nil {
			return newSyntaxError(rest, match)
		}
	}

	if matches := gvalPositionAnywhere.FindAllStringSubmatchIndex(message, -1); len(matches) > 0 {
		return newSyntaxError(message, matches[len(matches)-1])
	}

	return SyntaxError{Message: message}
}

// newSyntaxError builds a SyntaxError from a position match (start line, start column, end line, end column)
// followed by the message
func newSyntaxError(text string, match []int) SyntaxError {
	group := func(i int) int {
		if match[2*i] < 0 {
			return 0
		}
		n, _ := strconv.Atoi(text[match[2*i]:match[2*i+1]])
		return n
	}

	syntaxError := SyntaxError{
		Message:   text[match[1]:],
		Line:      group(1),
		Column:    group(2),
		EndLine:   group(3),
		EndColumn: group(4),
	}
	if syntaxError.Line == 0 {
		// No token was read (empty or blank expression): the error is at the end position
		syntaxError.Line = syntaxError.EndLine
		syntaxError.Column = syntaxError.EndColumn
	}
	return syntaxError
}
