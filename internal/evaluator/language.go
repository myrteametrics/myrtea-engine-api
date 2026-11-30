package evaluator

import (
	"strings"
	"sync"

	"github.com/myrteametrics/myrtea-sdk/v5/expression"
	"github.com/myrteametrics/myrtea-sdk/v5/utils"
)

// GlobalVariablePrefix is the prefix under which the evaluation exposes the global variables:
// the global variable "x" is read as global_x (myrtea-sdk expression.GlobalVariables)
const GlobalVariablePrefix = "global_"

// Value types used by the language description.
// "date" is a date held in a string (dates have no literal and no type of their own),
// "duration" a Go duration string such as "1h30m", "time" the Go time value returned by date().
const (
	TypeAny      = "any"
	TypeNumber   = "number"
	TypeString   = "string"
	TypeBoolean  = "boolean"
	TypeDate     = "date"
	TypeDuration = "duration"
	TypeArray    = "array"
	TypeObject   = "object"
	TypeTime     = "time"
)

// LanguageDescription describes the expression language (gval with the myrtea functions, expression.LangEval)
// as the engine evaluates it, for expression editors
type LanguageDescription struct {
	Functions       []FunctionDescription `json:"functions"`
	InfixOperators  []OperatorDescription `json:"infixOperators"`
	PrefixOperators []OperatorDescription `json:"prefixOperators"`
	// Ternary describes the postfix conditional operator "a ? b : c"
	Ternary   OperatorDescription   `json:"ternary"`
	Constants []ConstantDescription `json:"constants"`
	// DateKeywords are the variables the evaluation adds when they are absent from the variables
	DateKeywords []KeywordDescription `json:"dateKeywords"`
	// DateLayout is the Go layout of the dates returned by the date keywords and the date functions
	DateLayout string `json:"dateLayout"`
	// GlobalVariablePrefix is the prefix of the global variables: the global variable "x" is read as global_x
	GlobalVariablePrefix string `json:"globalVariablePrefix"`
	// GlobalVariableType is the type of the value of every global variable
	GlobalVariableType string `json:"globalVariableType"`
}

// FunctionDescription describes a function callable in an expression.
// Argument counts are checked at evaluation, not at parse time.
type FunctionDescription struct {
	Name       string                 `json:"name"`
	Parameters []ParameterDescription `json:"parameters"`
	// Variadic is true when the last parameter can be repeated
	Variadic bool `json:"variadic"`
	MinArgs  int  `json:"minArgs"`
	// MaxArgs is null when the function accepts any number of arguments
	MaxArgs     *int   `json:"maxArgs"`
	ReturnType  string `json:"returnType"`
	Description string `json:"description"`
	Example     string `json:"example"`
	// Caveat warns about a behaviour that differs from what the name or the description suggests
	Caveat string `json:"caveat,omitempty"`
}

// ParameterDescription describes a function parameter
type ParameterDescription struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Optional bool   `json:"optional"`
}

// OperatorDescription describes an operator. Precedence is set for infix operators, a higher value binds tighter;
// operators of the same precedence are applied from left to right.
type OperatorDescription struct {
	Symbol      string `json:"symbol"`
	Precedence  int    `json:"precedence"`
	Description string `json:"description"`
}

// ConstantDescription describes a named constant
type ConstantDescription struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

// KeywordDescription describes an implicit variable
type KeywordDescription struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Deprecated  bool   `json:"deprecated,omitempty"`
}

func maxArgs(n int) *int { return &n }

func param(name string, typ string) ParameterDescription {
	return ParameterDescription{Name: name, Type: typ}
}

func optionalParam(name string, typ string) ParameterDescription {
	return ParameterDescription{Name: name, Type: typ, Optional: true}
}

const typedSliceCaveat = "Only accepts a Go-typed list: arrays written in an expression and fact data are generic arrays, " +
	"for which it always fails with \"Not suported input type in function length\"."

// Language returns the description of the expression language.
// It is written from the myrtea-sdk source (expression package) of the version the API is built with;
// TestLanguageMatchesEvaluation checks it against the evaluation.
func Language() LanguageDescription {
	return LanguageDescription{
		Functions:       adaptToEngine(languageFunctions(), probeEngine()),
		InfixOperators:  languageInfixOperators(),
		PrefixOperators: languagePrefixOperators(),
		Ternary: OperatorDescription{
			Symbol: "?",
			Description: "a ? b : c returns b when a is neither nil nor a zero value (false, 0, \"\"), c otherwise; " +
				"a is the whole expression on its left and \": c\" is optional (nil when omitted).",
		},
		Constants: []ConstantDescription{
			{Name: "true", Type: TypeBoolean, Description: "Boolean true (lowercase only)."},
			{Name: "false", Type: TypeBoolean, Description: "Boolean false (lowercase only)."},
		},
		DateKeywords: []KeywordDescription{
			{Name: "now", Type: TypeDate, Description: "Current date and time, with the UTC offset of the server."},
			{Name: "startofday", Type: TypeDate, Description: "Midnight starting the current day."},
			{Name: "startofnextday", Type: TypeDate, Description: "Midnight starting the next day."},
			{Name: "startofmonth", Type: TypeDate, Description: "Midnight starting the current month."},
			{Name: "begin", Type: TypeDate, Description: "Midnight starting the current day; use startofday.", Deprecated: true},
		},
		DateLayout:           utils.TimeLayoutWithZone,
		GlobalVariablePrefix: GlobalVariablePrefix,
		GlobalVariableType:   TypeString,
	}
}

func languageInfixOperators() []OperatorDescription {
	return []OperatorDescription{
		{Symbol: "??", Precedence: 0, Description: "Returns the left value unless it is nil or a zero value, the right value otherwise."},
		{Symbol: "||", Precedence: 20, Description: "Logical or, short-circuited; nil counts as false."},
		{Symbol: "&&", Precedence: 21, Description: "Logical and, short-circuited; nil counts as false."},
		{Symbol: "==", Precedence: 40, Description: "Equality of numbers, strings, booleans, or deep equality of other values."},
		{Symbol: "!=", Precedence: 40, Description: "Inequality, the opposite of ==."},
		{Symbol: ">", Precedence: 40, Description: "Greater than; two strings, even numeric ones, are compared as text."},
		{Symbol: ">=", Precedence: 40, Description: "Greater than or equal; two strings, even numeric ones, are compared as text."},
		{Symbol: "<", Precedence: 40, Description: "Less than; two strings, even numeric ones, are compared as text."},
		{Symbol: "<=", Precedence: 40, Description: "Less than or equal; two strings, even numeric ones, are compared as text."},
		{Symbol: "=~", Precedence: 40, Description: "True when the left string matches the right regular expression (Go RE2 syntax)."},
		{Symbol: "!~", Precedence: 40, Description: "True when the left string does not match the right regular expression."},
		{Symbol: "in", Precedence: 40, Description: "True when the left value is an element of the right array."},
		{Symbol: "^", Precedence: 60, Description: "Bitwise exclusive or of the integer parts."},
		{Symbol: "&", Precedence: 60, Description: "Bitwise and of the integer parts."},
		{Symbol: "|", Precedence: 60, Description: "Bitwise or of the integer parts."},
		{Symbol: "<<", Precedence: 90, Description: "Left shift of the integer parts."},
		{Symbol: ">>", Precedence: 90, Description: "Right shift of the integer parts."},
		{Symbol: "+", Precedence: 120, Description: "Addition of numbers, per key on objects, otherwise concatenation of the two values as text."},
		{Symbol: "-", Precedence: 120, Description: "Subtraction of numbers, per key on objects."},
		{Symbol: "*", Precedence: 150, Description: "Multiplication of numbers, per key on objects."},
		{Symbol: "/", Precedence: 150, Description: "Division of numbers, per key on objects."},
		{Symbol: "%", Precedence: 150, Description: "Remainder of the division of two numbers."},
		{Symbol: "**", Precedence: 200, Description: "Power of two numbers."},
	}
}

func languagePrefixOperators() []OperatorDescription {
	return []OperatorDescription{
		{Symbol: "-", Description: "Negation of a number or of a numeric string."},
		{Symbol: "!", Description: "Logical not; nil counts as false."},
		{Symbol: "~", Description: "Bitwise not of the integer part."},
	}
}

func languageFunctions() []FunctionDescription {
	return []FunctionDescription{
		// Math (expression.LangExprMath)
		{
			Name: "length", Parameters: []ParameterDescription{param("value", TypeAny)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeNumber, Description: "Returns the number of elements of an array.",
			Example: `length([1, 2, 3])`,
			Caveat:  "Returns 1 for any other non-nil value, including a string or an object, and fails on nil.",
		},
		{
			Name: "max", Parameters: []ParameterDescription{param("values", TypeArray)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeAny, Description: "Returns the greatest element of a list of numbers or strings.",
			Example: `max(values)`, Caveat: typedSliceCaveat,
		},
		{
			Name: "min", Parameters: []ParameterDescription{param("values", TypeArray)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeAny, Description: "Returns the smallest element of a list of numbers or strings.",
			Example: `min(values)`, Caveat: typedSliceCaveat,
		},
		{
			Name: "sum", Parameters: []ParameterDescription{param("values", TypeArray)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeNumber, Description: "Returns the sum of a list of numbers.",
			Example: `sum(values)`, Caveat: typedSliceCaveat,
		},
		{
			Name: "average", Parameters: []ParameterDescription{param("values", TypeArray)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeNumber, Description: "Returns the average of a list of numbers.",
			Example: `average(values)`, Caveat: typedSliceCaveat,
		},
		{
			Name: "roundToDecimal", Parameters: []ParameterDescription{param("value", TypeNumber), param("decimalPlaces", TypeNumber)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeNumber,
			Description: "Rounds a number to a non-negative number of decimal places.",
			Example:     `roundToDecimal(12.3456, 2)`,
			Caveat:      "The value must be a number: a numeric string fails with \"first argument must be a float64\".",
		},
		{
			Name: "safeDivide", Parameters: []ParameterDescription{param("dividend", TypeNumber), param("divisor", TypeNumber)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeNumber,
			Description: "Divides two numbers or numeric strings, returning 0 when the divisor is 0 or not a number.",
			Example:     `safeDivide(a, b)`,
		},
		{
			Name: "abs", Parameters: []ParameterDescription{param("value", TypeNumber)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeNumber, Description: "Returns the absolute value of a number or numeric string.",
			Example: `abs(-3)`,
		},
		// Date (expression.LangEvalDate)
		{
			Name: "dayOfWeek", Parameters: []ParameterDescription{param("date", TypeDate)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeNumber, Description: "Returns the day of the week of a date, from 1 (Monday) to 7 (Sunday).",
			Example: `dayOfWeek(now)`,
		},
		{
			Name: "day", Parameters: []ParameterDescription{param("date", TypeDate)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeNumber, Description: "Returns the day of the month of a date.",
			Example: `day(now)`,
		},
		{
			Name: "month", Parameters: []ParameterDescription{param("date", TypeDate)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeNumber, Description: "Returns the month of a date, from 1 to 12.",
			Example: `month(now)`,
		},
		{
			Name: "year", Parameters: []ParameterDescription{param("date", TypeDate)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeNumber, Description: "Returns the year of a date.",
			Example: `year(now)`,
		},
		{
			Name: "startOf", Parameters: []ParameterDescription{param("date", TypeDate), param("unit", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeDate,
			Description: "Returns the start of the \"day\", \"month\" or \"year\" of a date.",
			Example:     `startOf(now, "month")`,
		},
		{
			Name: "endOf", Parameters: []ParameterDescription{param("date", TypeDate), param("unit", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeDate,
			Description: "Returns the end of the \"day\", \"month\" or \"year\" of a date.",
			Example:     `endOf(now, "day")`,
		},
		{
			Name: "datemillis", Parameters: []ParameterDescription{param("date", TypeDate)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeNumber, Description: "Returns a date as milliseconds since the Unix epoch.",
			Example: `datemillis(now)`,
		},
		{
			Name: "calendar_add", Parameters: []ParameterDescription{param("date", TypeDate), param("duration", TypeDuration)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeDate,
			Description: "Adds a duration to a date.",
			Example:     `calendar_add(now, "-1h30m")`,
			Caveat:      "Plain duration: no calendar is involved despite the name; use calendar_add_od for open days.",
		},
		{
			Name: "calendar_delay", Parameters: []ParameterDescription{param("from", TypeDate), param("to", TypeDate)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeNumber,
			Description: "Returns the milliseconds from the first date to the second one.",
			Example:     `calendar_delay(startofday, now)`,
			Caveat:      "Plain delay: no calendar is involved despite the name; use calendar_delay_od for open days.",
		},
		{
			Name: "truncate_date", Parameters: []ParameterDescription{param("date", TypeDate), param("duration", TypeDuration)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeDate,
			Description: "Truncates the wall clock of a date to a multiple of a duration.",
			Example:     `truncate_date(now, "15m")`,
		},
		{
			Name: "extract_from_date", Parameters: []ParameterDescription{param("date", TypeDate), param("component", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeNumber,
			Description: "Returns the \"year\", \"month\", \"day\", \"hour\", \"minute\" or \"second\" of a date.",
			Example:     `extract_from_date(now, "hour")`,
			Caveat:      "\"dayOfMonth\" returns the day of the week (1 for Monday), not the day of the month: use \"day\".",
		},
		{
			Name: "format_date", Parameters: []ParameterDescription{param("date", TypeDate), param("layout", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeString,
			Description: "Formats a date with a Go layout such as \"02/01/2006 15:04\".",
			Example:     `format_date(now, "02/01/2006")`,
			Caveat:      "A layout that is not a Go layout is returned as is, without error.",
		},
		{
			Name: "set_timezone", Parameters: []ParameterDescription{param("date", TypeDate), param("timezone", TypeString), optionalParam("layout", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(3), ReturnType: TypeDate,
			Description: "States the IANA timezone of a date without offset, or converts a date with an offset to it.",
			Example:     `set_timezone("2026-01-02 08:00:00", "Europe/Paris")`,
		},
		{
			Name: "convert_timezone", Parameters: []ParameterDescription{param("date", TypeDate), param("timezone", TypeString), optionalParam("layout", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(3), ReturnType: TypeDate,
			Description: "Expresses a date in an IANA timezone, keeping its instant; a date without offset is read as UTC.",
			Example:     `convert_timezone(now, "Europe/Paris")`,
		},
		{
			Name: "get_value_current_day", Parameters: []ParameterDescription{param("values", TypeArray), param("days", TypeArray), param("default", TypeAny)},
			MinArgs: 3, MaxArgs: maxArgs(3), ReturnType: TypeAny,
			Description: "Returns the value matching the current day among lowercase English day names, or the default value.",
			Example:     `get_value_current_day([10, 20], ["monday", "friday"], 0)`,
			Caveat:      "The current day is the day of the server clock, not the one of the now keyword.",
		},
		{
			Name: "get_formatted_duration",
			Parameters: []ParameterDescription{param("duration", TypeNumber), param("unit", TypeString), param("format", TypeString),
				param("separator", TypeString), param("keepSeparator", TypeBoolean), param("printZeroValues", TypeBoolean)},
			MinArgs: 6, MaxArgs: maxArgs(6), ReturnType: TypeString,
			Description: "Formats a duration in \"ms\", \"s\", \"m\", \"h\" or \"d\" with the {d}, {h}, {m}, {s} and {ms} placeholders.",
			Example:     `get_formatted_duration(5400, "s", "{h}h {m}min", " ", true, false)`,
			Caveat:      "Invalid arguments give an error text as the result instead of an evaluation error.",
		},
		{
			Name: "numberWithoutExponent", Parameters: []ParameterDescription{param("value", TypeNumber)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeString, Description: "Formats a number or numeric string without exponent.",
			Example: `numberWithoutExponent(1e21)`,
		},
		{
			Name: "once_today_at_hour", Parameters: []ParameterDescription{param("now", TypeDate), param("time", TypeString), param("timezone", TypeString)},
			MinArgs: 3, MaxArgs: maxArgs(3), ReturnType: TypeBoolean,
			Description: "True when the date matches a local time such as \"23h\" or \"23h30m\", in \"auto\" (Europe/Paris) or a UTC offset such as \"+2h\".",
			Example:     `once_today_at_hour(now, "8h30m", "auto")`,
		},
		{
			Name: "generate_time_range_indexes", Parameters: []ParameterDescription{param("template", TypeString), optionalParam("offset", TypeNumber)},
			MinArgs: 1, MaxArgs: maxArgs(2), ReturnType: TypeString,
			Description: "Returns the comma-separated index names of a template such as \"index-YYYY.MM\" from now to an offset in periods.",
			Example:     `generate_time_range_indexes("index-YYYY.MM.DD", -2)`,
			Caveat:      "Hourly templates (YYYYMMDDHH, YYYY-MM-DD-HH) are detected as daily ones.",
		},
		{
			Name: "cron_threshold", Parameters: []ParameterDescription{param("now", TypeDate), param("default", TypeNumber), optionalParam("entries", TypeObject)},
			Variadic: true, MinArgs: 2, ReturnType: TypeNumber,
			Description: "Returns the threshold of the highest-priority {\"cron\", \"duration\", \"threshold\", \"priority\"} entry active at a date, or the default.",
			Example:     `cron_threshold(now, 0, {"cron": "0 5 * * *", "duration": "1h", "threshold": 1000})`,
			Caveat:      "Cron expressions are evaluated in UTC.",
		},
		// Open days (expression.LangEvalDateOpenDays)
		{
			Name: "calendar_add_od", Parameters: []ParameterDescription{param("date", TypeDate), param("duration", TypeDuration), optionalParam("calendar", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(3), ReturnType: TypeDate,
			Description: "Adds a duration of open time to a date, using a named calendar or the default one.",
			Example:     `calendar_add_od(now, "24h")`,
		},
		{
			Name: "calendar_delay_od", Parameters: []ParameterDescription{param("from", TypeDate), param("to", TypeDate), optionalParam("calendar", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(3), ReturnType: TypeNumber,
			Description: "Returns the milliseconds of open time between two dates, using a named calendar or the default one.",
			Example:     `calendar_delay_od(startofday, now)`,
		},
		// Map (expression.LangEvalMap)
		{
			Name: "flatten_fact", Parameters: []ParameterDescription{param("items", TypeArray), param("keyPath", TypeString), param("valuePath", TypeString)},
			MinArgs: 3, MaxArgs: maxArgs(3), ReturnType: TypeObject,
			Description: "Builds an object from an array of objects, keyed by the value at keyPath, holding the value at valuePath.",
			Example:     `flatten_fact(fact.buckets.city, "key", "aggs.count.value")`,
			Caveat:      "Returns nil, an evaluation error, as soon as one element lacks one of the paths.",
		},
		// String (expression.LangEvalString)
		{
			Name: "replace", Parameters: []ParameterDescription{param("text", TypeString), param("old", TypeString), param("new", TypeString)},
			MinArgs: 3, MaxArgs: maxArgs(3), ReturnType: TypeString,
			Description: "Replaces every occurrence of a text, literally (not a regular expression).",
			Example:     `replace("a-b-c", "-", "/")`,
		},
		// Slice (expression.LangEvalSlice)
		{
			Name: "contains", Parameters: []ParameterDescription{param("values", TypeArray), param("value", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeBoolean,
			Description: "True when an array holds a string.",
			Example:     `contains(["a", "b"], "b")`,
			Caveat:      "Only string elements are compared; with a string as first argument it tests equality, not inclusion.",
		},
		{
			Name: "append", Parameters: []ParameterDescription{param("values", TypeAny)},
			Variadic: true, MinArgs: 1, ReturnType: TypeArray,
			Description: "Returns an array of the arguments, the elements of array arguments being added one by one.",
			Example:     `append([1, 2], 3)`,
		},
		{
			Name: "filter", Parameters: []ParameterDescription{param("values", TypeArray), param("kept", TypeAny)},
			Variadic: true, MinArgs: 2, ReturnType: TypeArray,
			Description: "Returns the elements of an array equal to one of the other arguments.",
			Example:     `filter(["a", "b", "c"], "a", "c")`,
		},
		{
			Name: "exclude", Parameters: []ParameterDescription{param("values", TypeArray), param("excluded", TypeAny)},
			Variadic: true, MinArgs: 2, ReturnType: TypeArray,
			Description: "Returns the elements of an array equal to none of the other arguments.",
			Example:     `exclude(["a", "b", "c"], "b")`,
		},
		{
			Name: "sort", Parameters: []ParameterDescription{param("values", TypeArray), optionalParam("order", TypeString)},
			MinArgs: 1, MaxArgs: maxArgs(2), ReturnType: TypeArray,
			Description: "Sorts an array of numbers or of strings, \"asc\" (default) or \"desc\".",
			Example:     `sort([3, 1, 2], "desc")`,
		},
		{
			Name: "join", Parameters: []ParameterDescription{param("values", TypeArray), param("separator", TypeString)},
			MinArgs: 2, MaxArgs: maxArgs(2), ReturnType: TypeString,
			Description: "Joins the elements of an array, written as text, with a separator.",
			Example:     `join(["a", "b"], ", ")`,
		},
		// URL (expression.LangEvalUrl)
		{
			Name: "url_encode", Parameters: []ParameterDescription{param("text", TypeString)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeString, Description: "Escapes a text for a URL query.",
			Example: `url_encode("a b&c")`,
		},
		{
			Name: "url_decode", Parameters: []ParameterDescription{param("text", TypeString)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeString, Description: "Unescapes a URL query text.",
			Example: `url_decode("a+b%26c")`,
		},
		// gval
		{
			Name: "date", Parameters: []ParameterDescription{param("text", TypeString)}, MinArgs: 1, MaxArgs: maxArgs(1),
			ReturnType: TypeTime, Description: "Parses a date into a time value, in the server timezone when the text has no offset.",
			Example: `date("2026-01-02") < date("2026-02-01")`,
			Caveat:  "The other date functions expect dates as strings and cannot take its result.",
		},
	}
}

// PrefixGlobalVariables returns the global variables (as stored, without prefix) keyed the way expressions read them
func PrefixGlobalVariables(globals map[string]interface{}) map[string]interface{} {
	prefixed := make(map[string]interface{}, len(globals))
	for k, v := range globals {
		prefixed[GlobalVariablePrefix+k] = v
	}
	return prefixed
}

// EngineBehaviour records the behaviours of the expression functions that changed across myrtea-sdk versions,
// as observed on the engine the API is built with
type EngineBehaviour struct {
	// TypedSlicesOnly is true when max, min, sum and average fail on the arrays written in expressions (myrtea-sdk <= v5.4.7)
	TypedSlicesOnly bool
	// DayOfMonthIsWeekday is true when extract_from_date(date, "dayOfMonth") returns the weekday (myrtea-sdk <= v5.4.7)
	DayOfMonthIsWeekday bool
	// HourlyIndexesAsDaily is true when generate_time_range_indexes takes the hourly templates for daily ones (myrtea-sdk <= v5.4.7)
	HourlyIndexesAsDaily bool
}

var (
	engineBehaviour     EngineBehaviour
	engineBehaviourOnce sync.Once
)

// probeEngine evaluates a few expressions once to tell which behaviours the engine has
func probeEngine() EngineBehaviour {
	engineBehaviourOnce.Do(func() {
		evaluate := func(expr string) (interface{}, error) {
			return expression.LangEval.Evaluate(expr, map[string]interface{}{})
		}

		_, err := evaluate(`max([1, 2])`)
		engineBehaviour.TypedSlicesOnly = err != nil

		day, err := evaluate(`extract_from_date("2020-02-08", "dayOfMonth")`) // a Saturday
		engineBehaviour.DayOfMonthIsWeekday = err != nil || day != 8

		indexes, err := evaluate(`generate_time_range_indexes("x-YYYYMMDDHH")`)
		text, _ := indexes.(string)
		engineBehaviour.HourlyIndexesAsDaily = err != nil || len(strings.TrimPrefix(text, "x-")) != len("2006010215")
	})
	return engineBehaviour
}

// adaptToEngine adjusts the descriptions of the functions whose behaviour depends on the myrtea-sdk version
func adaptToEngine(functions []FunctionDescription, behaviour EngineBehaviour) []FunctionDescription {
	for i := range functions {
		f := &functions[i]
		switch f.Name {
		case "max", "min", "sum", "average":
			if !behaviour.TypedSlicesOnly {
				f.Example = f.Name + "([3, 1, 2])"
				if f.Name == "max" || f.Name == "min" {
					f.Description = strings.TrimSuffix(f.Description, ".") + "; numeric strings count as numbers, other strings are compared as text."
				} else {
					f.Description = strings.TrimSuffix(f.Description, ".") + "; numeric strings count as numbers."
				}
				f.Caveat = "An empty array is an evaluation error."
			}
		case "extract_from_date":
			if !behaviour.DayOfMonthIsWeekday {
				f.Description = "Returns the \"year\", \"month\", \"day\" (or \"dayOfMonth\"), \"dayOfWeek\" (1 for Monday), \"hour\", \"minute\" or \"second\" of a date."
				f.Example = `extract_from_date(now, "dayOfWeek")`
				f.Caveat = ""
			}
		case "generate_time_range_indexes":
			if !behaviour.HourlyIndexesAsDaily {
				f.Caveat = ""
			}
		}
	}
	return functions
}
