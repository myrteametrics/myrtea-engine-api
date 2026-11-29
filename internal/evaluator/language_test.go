package evaluator

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/myrteametrics/myrtea-sdk/v5/expression"
)

// fixedTime is the date the date keywords are computed at in these tests
var fixedTime = time.Date(2026, 1, 5, 8, 30, 0, 0, time.FixedZone("", 3600))

// evaluate runs an expression the way the engine does, without failing on a nil result
func evaluate(expr string, variables map[string]interface{}) (interface{}, error) {
	vars := make(map[string]interface{}, len(variables))
	for k, v := range variables {
		vars[k] = v
	}
	for k, v := range expression.GetDateKeywords(fixedTime) {
		if _, found := vars[k]; !found {
			vars[k] = v
		}
	}
	return expression.LangEval.Evaluate(expr, vars)
}

// isUnknownFunction reports whether an evaluation error means that the function does not exist:
// an unknown name resolves to a nil variable, which gval then fails to call
func isUnknownFunction(name string, err error) bool {
	return err != nil && strings.Contains(err.Error(), fmt.Sprintf("could not call '%s' type <nil>", name))
}

// validArguments are argument lists accepted by each function, at its minimum and maximum argument counts.
// They need no calendar, plugin, database or Elasticsearch.
var validArguments = map[string][][]string{
	"length":                      {{`[1, 2]`}},
	"max":                         {{`values`}},
	"min":                         {{`values`}},
	"sum":                         {{`values`}},
	"average":                     {{`values`}},
	"roundToDecimal":              {{`1.234`, `2`}},
	"safeDivide":                  {{`1`, `2`}},
	"abs":                         {{`-1`}},
	"dayOfWeek":                   {{`now`}},
	"day":                         {{`now`}},
	"month":                       {{`now`}},
	"year":                        {{`now`}},
	"startOf":                     {{`now`, `"day"`}},
	"endOf":                       {{`now`, `"day"`}},
	"datemillis":                  {{`now`}},
	"calendar_add":                {{`now`, `"1h"`}},
	"calendar_delay":              {{`startofday`, `now`}},
	"truncate_date":               {{`now`, `"1h"`}},
	"extract_from_date":           {{`now`, `"hour"`}},
	"format_date":                 {{`now`, `"2006"`}},
	"set_timezone":                {{`now`, `"UTC"`}, {`now`, `"UTC"`, `"2006"`}},
	"convert_timezone":            {{`now`, `"UTC"`}, {`now`, `"UTC"`, `"2006"`}},
	"get_value_current_day":       {{`[1]`, `["monday"]`, `0`}},
	"get_formatted_duration":      {{`90`, `"s"`, `"{m}:{s}"`, `":"`, `true`, `true`}},
	"numberWithoutExponent":       {{`1e21`}},
	"once_today_at_hour":          {{`now`, `"8h"`, `"auto"`}},
	"generate_time_range_indexes": {{`"x-YYYY.MM"`}, {`"x-YYYY.MM"`, `-1`}},
	"cron_threshold":              {{`now`, `0`}, {`now`, `0`, `{"cron": "0 5 * * *", "duration": "1h", "threshold": 1}`, `{"cron": "0 6 * * *", "duration": "1h", "threshold": 2}`}},
	"flatten_fact":                {{`[{"k": "a", "v": 1}]`, `"k"`, `"v"`}},
	"replace":                     {{`"a"`, `"a"`, `"b"`}},
	"contains":                    {{`["a"]`, `"a"`}},
	"append":                      {{`1`}, {`1`, `[2, 3]`, `4`, `5`}},
	"filter":                      {{`[1, 2]`, `1`}, {`[1, 2, 3]`, `1`, `2`, `3`}},
	"exclude":                     {{`[1, 2]`, `1`}, {`[1, 2, 3]`, `1`, `2`, `3`}},
	"sort":                        {{`[2, 1]`}, {`[2, 1]`, `"desc"`}},
	"join":                        {{`[1, 2]`, `"-"`}},
	"url_encode":                  {{`"a b"`}},
	"url_decode":                  {{`"a+b"`}},
	"date":                        {{`"2026-01-02"`}},
	// The default calendar and "default-fr" are defined by myrtea-sdk, without database
	"calendar_add_od":   {{`now`, `"1h"`}, {`now`, `"1h"`, `"default-fr"`}},
	"calendar_delay_od": {{`startofday`, `now`}, {`startofday`, `now`, `"default-fr"`}},
}

var exampleVariables = map[string]interface{}{
	"values": []float64{1, 2, 3},
	"a":      10.0,
	"b":      4.0,
	"fact": map[string]interface{}{
		"buckets": map[string]interface{}{
			"city": []interface{}{
				map[string]interface{}{"key": "Paris", "aggs": map[string]interface{}{"count": map[string]interface{}{"value": 3.0}}},
			},
		},
	},
}

func TestLanguageMatchesEvaluation(t *testing.T) {
	language := Language()
	described := make(map[string]bool)

	for _, f := range language.Functions {
		t.Run(f.Name, func(t *testing.T) {
			if described[f.Name] {
				t.Fatalf("function %s is described twice", f.Name)
			}
			described[f.Name] = true

			// The function exists in the evaluation language
			if _, err := evaluate(f.Name+"()", nil); isUnknownFunction(f.Name, err) {
				t.Fatalf("function %s is not callable: %v", f.Name, err)
			}

			// The description is consistent
			if f.Description == "" || f.Example == "" || f.ReturnType == "" {
				t.Errorf("function %s lacks a description, an example or a return type", f.Name)
			}
			if f.Variadic != (f.MaxArgs == nil) {
				t.Errorf("function %s: variadic %v but maxArgs %v", f.Name, f.Variadic, f.MaxArgs)
			}
			required := 0
			for _, p := range f.Parameters {
				if !p.Optional {
					required++
				}
			}
			if required != f.MinArgs {
				t.Errorf("function %s: %d required parameters but minArgs %d", f.Name, required, f.MinArgs)
			}
			if f.MaxArgs != nil && *f.MaxArgs != len(f.Parameters) {
				t.Errorf("function %s: %d parameters but maxArgs %d", f.Name, len(f.Parameters), *f.MaxArgs)
			}

			// The example is a valid expression
			if _, err := evaluate(f.Example, exampleVariables); err != nil {
				t.Errorf("example %s fails: %v", f.Example, err)
			}

			argumentLists, found := validArguments[f.Name]
			if !found {
				t.Fatalf("no valid arguments known to test function %s", f.Name)
			}
			counts := make(map[int]bool)
			for _, args := range argumentLists {
				expr := fmt.Sprintf("%s(%s)", f.Name, strings.Join(args, ", "))
				if _, err := evaluate(expr, exampleVariables); err != nil {
					t.Errorf("%s fails: %v", expr, err)
				}
				counts[len(args)] = true
			}
			if !counts[f.MinArgs] {
				t.Errorf("no valid argument list with minArgs (%d) arguments", f.MinArgs)
			}
			if f.MaxArgs != nil && !counts[*f.MaxArgs] {
				t.Errorf("no valid argument list with maxArgs (%d) arguments", *f.MaxArgs)
			}

			// Fewer arguments than minArgs, or more than maxArgs, are refused
			longest := argumentLists[len(argumentLists)-1]
			checkArityBounds(t, f, append(append([]string{}, longest...), longest[len(longest)-1]))
		})
	}

	// The functions the test knows about are all described
	for name := range validArguments {
		if !described[name] {
			t.Errorf("function %s has test arguments but is not described", name)
		}
	}
}

// checkArityBounds evaluates f with one argument less than minArgs and one more than maxArgs, taken from args
func checkArityBounds(t *testing.T, f FunctionDescription, args []string) {
	t.Helper()
	if f.MinArgs > 0 {
		expr := fmt.Sprintf("%s(%s)", f.Name, strings.Join(args[:f.MinArgs-1], ", "))
		if _, err := evaluate(expr, exampleVariables); err == nil {
			t.Errorf("%s succeeds with fewer than %d arguments", expr, f.MinArgs)
		}
	}
	if f.MaxArgs != nil {
		if len(args) <= *f.MaxArgs {
			t.Fatalf("not enough arguments to test the maximum of %s", f.Name)
		}
		expr := fmt.Sprintf("%s(%s)", f.Name, strings.Join(args[:*f.MaxArgs+1], ", "))
		if _, err := evaluate(expr, exampleVariables); err == nil {
			t.Errorf("%s succeeds with more than %d arguments", expr, *f.MaxArgs)
		}
	}
}

func TestLanguageOperators(t *testing.T) {
	language := Language()

	// Every operator parses and evaluates
	for _, op := range language.InfixOperators {
		left, right := "6", "3"
		switch op.Symbol {
		case "=~", "!~":
			left, right = `"abc"`, `"b"`
		case "in":
			right = "[3, 6]"
		case "&&", "||":
			left, right = "true", "false"
		}
		expr := fmt.Sprintf("%s %s %s", left, op.Symbol, right)
		if _, err := evaluate(expr, nil); err != nil {
			t.Errorf("infix operator %s: %s fails: %v", op.Symbol, expr, err)
		}
	}
	for _, op := range language.PrefixOperators {
		operand := "3"
		if op.Symbol == "!" {
			operand = "true"
		}
		if _, err := evaluate(op.Symbol+operand, nil); err != nil {
			t.Errorf("prefix operator %s fails: %v", op.Symbol, err)
		}
	}
	for _, c := range language.Constants {
		if _, err := evaluate(c.Name, nil); err != nil {
			t.Errorf("constant %s fails: %v", c.Name, err)
		}
	}

	// Precedence and associativity, as described
	precedences := make(map[string]int)
	for _, op := range language.InfixOperators {
		precedences[op.Symbol] = op.Precedence
	}
	checks := []struct {
		expr     string
		expected interface{}
		tighter  string
		looser   string
	}{
		{expr: `1 + 2 * 3`, expected: 7.0, tighter: "*", looser: "+"},
		{expr: `2 * 3 ** 2`, expected: 18.0, tighter: "**", looser: "*"},
		{expr: `1 << 1 + 1`, expected: 4.0, tighter: "+", looser: "<<"},
		{expr: `1 | 1 << 1`, expected: 3.0, tighter: "<<", looser: "|"},
		{expr: `3 == 1 | 2`, expected: true, tighter: "|", looser: "=="},
		{expr: `true || 1 == 2 && false`, expected: true, tighter: "&&", looser: "||"},
		{expr: `nil ?? false || true`, expected: true, tighter: "||", looser: "??"},
		{expr: `2 ** 3 ** 2`, expected: 64.0}, // left to right
		{expr: `10 - 2 - 3`, expected: 5.0},   // left to right
		{expr: `1 + 1 == 2 ? "y" : "n"`, expected: "y"},
		{expr: `false ? 1 : 2 + 10`, expected: 12.0},
		{expr: `0 ? "a" : "b"`, expected: "b"},
		{expr: `"10" > "9"`, expected: false}, // two strings are compared as text
	}
	for _, check := range checks {
		got, err := evaluate(check.expr, nil)
		if err != nil || got != check.expected {
			t.Errorf("%s = %v (%v), expected %v", check.expr, got, err, check.expected)
		}
		if check.tighter != "" && precedences[check.tighter] <= precedences[check.looser] {
			t.Errorf("%s: %s is described as binding no tighter than %s", check.expr, check.tighter, check.looser)
		}
	}
}

func TestLanguageImplicitVariables(t *testing.T) {
	language := Language()

	keywords := expression.GetDateKeywords(fixedTime)
	if len(keywords) != len(language.DateKeywords) {
		t.Errorf("%d date keywords described, the evaluation adds %d", len(language.DateKeywords), len(keywords))
	}
	for _, keyword := range language.DateKeywords {
		value, found := keywords[keyword.Name]
		if !found {
			t.Errorf("date keyword %s is not added by the evaluation", keyword.Name)
			continue
		}
		if value != fixedTime.Format(language.DateLayout) && keyword.Name == "now" {
			t.Errorf("now is %v, not in the layout %s", value, language.DateLayout)
		}
	}

	// Global variables are read with the described prefix
	expression.G().Set("language_test_variable", "value")
	defer expression.G().Delete("language_test_variable")
	got, err := expression.Process(expression.LangEval, language.GlobalVariablePrefix+"language_test_variable", map[string]interface{}{})
	if err != nil || got != "value" {
		t.Errorf("global variable read as %s%s: %v (%v)", language.GlobalVariablePrefix, "language_test_variable", got, err)
	}
}

// The description follows the behaviour of the myrtea-sdk version the API is built with
func TestLanguageMatchesEngineBehaviour(t *testing.T) {
	behaviour := probeEngine()
	functions := make(map[string]FunctionDescription)
	for _, f := range Language().Functions {
		functions[f.Name] = f
	}

	for _, name := range []string{"max", "min", "sum", "average"} {
		f := functions[name]
		_, arrayErr := evaluate(name+"([3, 1, 2])", nil)
		_, emptyErr := evaluate(name+"([])", nil)
		if behaviour.TypedSlicesOnly {
			if arrayErr == nil || f.Caveat != typedSliceCaveat {
				t.Errorf("%s: arrays accepted (%v) or caveat missing (%q)", name, arrayErr, f.Caveat)
			}
		} else if arrayErr != nil || emptyErr == nil || !strings.Contains(f.Caveat, "empty array") {
			t.Errorf("%s: arrays refused (%v), empty array accepted (%v) or caveat %q", name, arrayErr, emptyErr, f.Caveat)
		}
	}

	extract := functions["extract_from_date"]
	day, _ := evaluate(`extract_from_date("2020-02-08", "dayOfMonth")`, nil)
	_, weekdayErr := evaluate(`extract_from_date("2020-02-08", "dayOfWeek")`, nil)
	if behaviour.DayOfMonthIsWeekday {
		if day != 6 || !strings.Contains(extract.Caveat, "dayOfMonth") || strings.Contains(extract.Description, "dayOfWeek") {
			t.Errorf("extract_from_date: dayOfMonth %v, description %q, caveat %q", day, extract.Description, extract.Caveat)
		}
	} else if day != 8 || weekdayErr != nil || extract.Caveat != "" || !strings.Contains(extract.Description, "dayOfWeek") {
		t.Errorf("extract_from_date: dayOfMonth %v, dayOfWeek %v, description %q, caveat %q", day, weekdayErr, extract.Description, extract.Caveat)
	}

	indexes := functions["generate_time_range_indexes"]
	hourly, _ := evaluate(`generate_time_range_indexes("x-YYYYMMDDHH")`, nil)
	hourlyText, _ := hourly.(string)
	isHourly := len(strings.TrimPrefix(hourlyText, "x-")) == 10
	if behaviour.HourlyIndexesAsDaily == isHourly || (indexes.Caveat != "") != behaviour.HourlyIndexesAsDaily {
		t.Errorf("generate_time_range_indexes: hourly result %q, caveat %q", hourlyText, indexes.Caveat)
	}
}
