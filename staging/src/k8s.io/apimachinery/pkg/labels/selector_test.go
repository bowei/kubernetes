/*
Copyright 2014 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package labels

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

var (
	ignoreDetail = cmpopts.IgnoreFields(field.Error{}, "Detail")
)

func TestSelectorParse(t *testing.T) {
	testGoodStrings := []string{
		"x=a,y=b,z=c",
		"",
		"x!=a,y=b",
		"x=",
		"x= ",
		"x=,z= ",
		"x= ,z= ",
		"!x",
		"x>1",
		"x>1,z<5",
	}
	testBadStrings := []string{
		"x=a||y=b",
		"x==a==b",
		"!x=a",
		"x<a",
	}
	for _, test := range testGoodStrings {
		lq, err := Parse(test)
		if err != nil {
			t.Errorf("%v: error %v (%#v)\n", test, err, err)
		}
		if strings.Replace(test, " ", "", -1) != lq.String() {
			t.Errorf("%v restring gave: %v\n", test, lq.String())
		}
	}
	for _, test := range testBadStrings {
		_, err := Parse(test)
		if err == nil {
			t.Errorf("%v: did not get expected error\n", test)
		}
	}
}

func TestDeterministicParse(t *testing.T) {
	s1, err := Parse("x=a,a=x")
	s2, err2 := Parse("a=x,x=a")
	if err != nil || err2 != nil {
		t.Errorf("Unexpected parse error")
	}
	if s1.String() != s2.String() {
		t.Errorf("Non-deterministic parse")
	}
}

func expectMatch(t *testing.T, selector string, ls Set) {
	lq, err := Parse(selector)
	if err != nil {
		t.Errorf("Unable to parse %v as a selector\n", selector)
		return
	}
	if !lq.Matches(ls) {
		t.Errorf("Wanted %s to match '%s', but it did not.\n", selector, ls)
	}
}

func expectNoMatch(t *testing.T, selector string, ls Set) {
	lq, err := Parse(selector)
	if err != nil {
		t.Errorf("Unable to parse %v as a selector\n", selector)
		return
	}
	if lq.Matches(ls) {
		t.Errorf("Wanted '%s' to not match '%s', but it did.", selector, ls)
	}
}

func TestEverything(t *testing.T) {
	if !Everything().Matches(Set{"x": "y"}) {
		t.Errorf("Nil selector didn't match")
	}
	if !Everything().Empty() {
		t.Errorf("Everything was not empty")
	}
}

func TestSelectorMatches(t *testing.T) {
	expectMatch(t, "", Set{"x": "y"})
	expectMatch(t, "x=y", Set{"x": "y"})
	expectMatch(t, "x=y,z=w", Set{"x": "y", "z": "w"})
	expectMatch(t, "x!=y,z!=w", Set{"x": "z", "z": "a"})
	expectMatch(t, "notin=in", Set{"notin": "in"}) // in and notin in exactMatch
	expectMatch(t, "x", Set{"x": "z"})
	expectMatch(t, "!x", Set{"y": "z"})
	expectMatch(t, "x>1", Set{"x": "2"})
	expectMatch(t, "x<1", Set{"x": "0"})
	expectNoMatch(t, "x=z", Set{})
	expectNoMatch(t, "x=y", Set{"x": "z"})
	expectNoMatch(t, "x=y,z=w", Set{"x": "w", "z": "w"})
	expectNoMatch(t, "x!=y,z!=w", Set{"x": "z", "z": "w"})
	expectNoMatch(t, "x", Set{"y": "z"})
	expectNoMatch(t, "!x", Set{"x": "z"})
	expectNoMatch(t, "x>1", Set{"x": "0"})
	expectNoMatch(t, "x<1", Set{"x": "2"})

	labelset := Set{
		"foo": "bar",
		"baz": "blah",
	}
	expectMatch(t, "foo=bar", labelset)
	expectMatch(t, "baz=blah", labelset)
	expectMatch(t, "foo=bar,baz=blah", labelset)
	expectNoMatch(t, "foo=blah", labelset)
	expectNoMatch(t, "baz=bar", labelset)
	expectNoMatch(t, "foo=bar,foobar=bar,baz=blah", labelset)
}

func expectMatchDirect(t *testing.T, selector, ls Set) {
	if !SelectorFromSet(selector).Matches(ls) {
		t.Errorf("Wanted %s to match '%s', but it did not.\n", selector, ls)
	}
}

//nolint:staticcheck,unused //iccheck // U1000 currently commented out in TODO of TestSetMatches
func expectNoMatchDirect(t *testing.T, selector, ls Set) {
	if SelectorFromSet(selector).Matches(ls) {
		t.Errorf("Wanted '%s' to not match '%s', but it did.", selector, ls)
	}
}

func TestSetMatches(t *testing.T) {
	labelset := Set{
		"foo": "bar",
		"baz": "blah",
	}
	expectMatchDirect(t, Set{}, labelset)
	expectMatchDirect(t, Set{"foo": "bar"}, labelset)
	expectMatchDirect(t, Set{"baz": "blah"}, labelset)
	expectMatchDirect(t, Set{"foo": "bar", "baz": "blah"}, labelset)

	//TODO: bad values not handled for the moment in SelectorFromSet
	//expectNoMatchDirect(t, Set{"foo": "=blah"}, labelset)
	//expectNoMatchDirect(t, Set{"baz": "=bar"}, labelset)
	//expectNoMatchDirect(t, Set{"foo": "=bar", "foobar": "bar", "baz": "blah"}, labelset)
}

func TestNilMapIsValid(t *testing.T) {
	selector := Set(nil).AsSelector()
	if selector == nil {
		t.Errorf("Selector for nil set should be Everything")
	}
	if !selector.Empty() {
		t.Errorf("Selector for nil set should be Empty")
	}
}

func TestSetIsEmpty(t *testing.T) {
	if !(Set{}).AsSelector().Empty() {
		t.Errorf("Empty set should be empty")
	}
	if !(NewSelector()).Empty() {
		t.Errorf("Nil Selector should be empty")
	}
}

func TestLexer(t *testing.T) {
	testcases := []struct {
		s string
		t Token
	}{
		{"", EndOfStringToken},
		{",", CommaToken},
		{"notin", NotInToken},
		{"in", InToken},
		{"=", EqualsToken},
		{"==", DoubleEqualsToken},
		{">", GreaterThanToken},
		{"<", LessThanToken},
		//Note that Lex returns the longest valid token found
		{"!", DoesNotExistToken},
		{"!=", NotEqualsToken},
		{"(", OpenParToken},
		{")", ClosedParToken},
		//Non-"special" characters are considered part of an identifier
		{"~", IdentifierToken},
		{"||", IdentifierToken},
	}
	for _, v := range testcases {
		l := &Lexer{s: v.s, pos: 0}
		token, lit := l.Lex()
		if token != v.t {
			t.Errorf("Got %d it should be %d for '%s'", token, v.t, v.s)
		}
		if v.t != ErrorToken && lit != v.s {
			t.Errorf("Got '%s' it should be '%s'", lit, v.s)
		}
	}
}

func TestLexerSequence(t *testing.T) {
	testcases := []struct {
		s string
		t []Token
	}{
		{"key in ( value )", []Token{IdentifierToken, InToken, OpenParToken, IdentifierToken, ClosedParToken}},
		{"key notin ( value )", []Token{IdentifierToken, NotInToken, OpenParToken, IdentifierToken, ClosedParToken}},
		{"key in ( value1, value2 )", []Token{IdentifierToken, InToken, OpenParToken, IdentifierToken, CommaToken, IdentifierToken, ClosedParToken}},
		{"key", []Token{IdentifierToken}},
		{"!key", []Token{DoesNotExistToken, IdentifierToken}},
		{"()", []Token{OpenParToken, ClosedParToken}},
		{"x in (),y", []Token{IdentifierToken, InToken, OpenParToken, ClosedParToken, CommaToken, IdentifierToken}},
		{"== != (), = notin", []Token{DoubleEqualsToken, NotEqualsToken, OpenParToken, ClosedParToken, CommaToken, EqualsToken, NotInToken}},
		{"key>2", []Token{IdentifierToken, GreaterThanToken, IdentifierToken}},
		{"key<1", []Token{IdentifierToken, LessThanToken, IdentifierToken}},
	}
	for _, v := range testcases {
		var tokens []Token
		l := &Lexer{s: v.s, pos: 0}
		for {
			token, _ := l.Lex()
			if token == EndOfStringToken {
				break
			}
			tokens = append(tokens, token)
		}
		if len(tokens) != len(v.t) {
			t.Errorf("Bad number of tokens for '%s %d, %d", v.s, len(tokens), len(v.t))
		}
		for i := 0; i < min(len(tokens), len(v.t)); i++ {
			if tokens[i] != v.t[i] {
				t.Errorf("Test '%s': Mismatching in token type found '%v' it should be '%v'", v.s, tokens[i], v.t[i])
			}
		}
	}
}
func TestParserLookahead(t *testing.T) {
	testcases := []struct {
		s string
		t []Token
	}{
		{"key in ( value )", []Token{IdentifierToken, InToken, OpenParToken, IdentifierToken, ClosedParToken, EndOfStringToken}},
		{"key notin ( value )", []Token{IdentifierToken, NotInToken, OpenParToken, IdentifierToken, ClosedParToken, EndOfStringToken}},
		{"key in ( value1, value2 )", []Token{IdentifierToken, InToken, OpenParToken, IdentifierToken, CommaToken, IdentifierToken, ClosedParToken, EndOfStringToken}},
		{"key", []Token{IdentifierToken, EndOfStringToken}},
		{"!key", []Token{DoesNotExistToken, IdentifierToken, EndOfStringToken}},
		{"()", []Token{OpenParToken, ClosedParToken, EndOfStringToken}},
		{"", []Token{EndOfStringToken}},
		{"x in (),y", []Token{IdentifierToken, InToken, OpenParToken, ClosedParToken, CommaToken, IdentifierToken, EndOfStringToken}},
		{"== != (), = notin", []Token{DoubleEqualsToken, NotEqualsToken, OpenParToken, ClosedParToken, CommaToken, EqualsToken, NotInToken, EndOfStringToken}},
		{"key>2", []Token{IdentifierToken, GreaterThanToken, IdentifierToken, EndOfStringToken}},
		{"key<1", []Token{IdentifierToken, LessThanToken, IdentifierToken, EndOfStringToken}},
	}
	for _, v := range testcases {
		p := &Parser{l: &Lexer{s: v.s, pos: 0}, position: 0}
		p.scan()
		if len(p.scannedItems) != len(v.t) {
			t.Errorf("Expected %d items found %d", len(v.t), len(p.scannedItems))
		}
		for {
			token, lit := p.lookahead(KeyAndOperator)

			token2, lit2 := p.consume(KeyAndOperator)
			if token == EndOfStringToken {
				break
			}
			if token != token2 || lit != lit2 {
				t.Errorf("Bad values")
			}
		}
	}
}

func TestParseOperator(t *testing.T) {
	testcases := []struct {
		token         string
		expectedError error
	}{
		{"in", nil},
		{"=", nil},
		{"==", nil},
		{">", nil},
		{"<", nil},
		{"notin", nil},
		{"!=", nil},
		{"!", fmt.Errorf("found '%s', expected: %v", selection.DoesNotExist, strings.Join(binaryOperators, ", "))},
		{"exists", fmt.Errorf("found '%s', expected: %v", selection.Exists, strings.Join(binaryOperators, ", "))},
		{"(", fmt.Errorf("found '%s', expected: %v", "(", strings.Join(binaryOperators, ", "))},
	}
	for _, testcase := range testcases {
		p := &Parser{l: &Lexer{s: testcase.token, pos: 0}, position: 0}
		p.scan()

		_, err := p.parseOperator()
		if ok := reflect.DeepEqual(testcase.expectedError, err); !ok {
			t.Errorf("\nexpect err [%v], \nactual err [%v]", testcase.expectedError, err)
		}
	}
}

func TestRequirementConstructor(t *testing.T) {
	requirementConstructorTests := []struct {
		Key     string
		Op      selection.Operator
		Vals    sets.String
		WantErr field.ErrorList
	}{
		{
			Key: "x1",
			Op:  selection.In,
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values",
					BadValue: []string{},
				},
			},
		},
		{
			Key:  "x2",
			Op:   selection.NotIn,
			Vals: sets.NewString(),
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values",
					BadValue: []string{},
				},
			},
		},
		{
			Key:  "x3",
			Op:   selection.In,
			Vals: sets.NewString("foo"),
		},
		{
			Key:  "x4",
			Op:   selection.NotIn,
			Vals: sets.NewString("foo"),
		},
		{
			Key:  "x5",
			Op:   selection.Equals,
			Vals: sets.NewString("foo", "bar"),
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values",
					BadValue: []string{"bar", "foo"},
				},
			},
		},
		{
			Key: "x6",
			Op:  selection.Exists,
		},
		{
			Key: "x7",
			Op:  selection.DoesNotExist,
		},
		{
			Key:  "x8",
			Op:   selection.Exists,
			Vals: sets.NewString("foo"),
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values",
					BadValue: []string{"foo"},
				},
			},
		},
		{
			Key:  "x9",
			Op:   selection.In,
			Vals: sets.NewString("bar"),
		},
		{
			Key:  "x10",
			Op:   selection.In,
			Vals: sets.NewString("bar"),
		},
		{
			Key:  "x11",
			Op:   selection.GreaterThan,
			Vals: sets.NewString("1"),
		},
		{
			Key:  "x12",
			Op:   selection.LessThan,
			Vals: sets.NewString("6"),
		},
		{
			Key: "x13",
			Op:  selection.GreaterThan,
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values",
					BadValue: []string{},
				},
			},
		},
		{
			Key:  "x14",
			Op:   selection.GreaterThan,
			Vals: sets.NewString("bar"),
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values[0]",
					BadValue: "bar",
				},
			},
		},
		{
			Key:  "x15",
			Op:   selection.LessThan,
			Vals: sets.NewString("bar"),
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values[0]",
					BadValue: "bar",
				},
			},
		},
		{
			Key: strings.Repeat("a", 254), //breaks DNS rule that len(key) <= 253
			Op:  selection.Exists,
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "key",
					BadValue: strings.Repeat("a", 254),
				},
			},
		},
		{
			Key:  "x16",
			Op:   selection.Equals,
			Vals: sets.NewString(strings.Repeat("a", 254)),
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values[0][x16]",
					BadValue: strings.Repeat("a", 254),
				},
			},
		},
		{
			Key:  "x17",
			Op:   selection.Equals,
			Vals: sets.NewString("a b"),
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values[0][x17]",
					BadValue: "a b",
				},
			},
		},
		{
			Key: "x18",
			Op:  "unsupportedOp",
			WantErr: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeNotSupported,
					Field:    "operator",
					BadValue: selection.Operator("unsupportedOp"),
				},
			},
		},
	}
	for _, rc := range requirementConstructorTests {
		_, err := NewRequirement(rc.Key, rc.Op, rc.Vals.List())
		if diff := cmp.Diff(rc.WantErr.ToAggregate(), err, ignoreDetail); diff != "" {
			t.Errorf("NewRequirement test %v returned unexpected error (-want,+got):\n%s", rc.Key, diff)
		}
	}
}

func newInternalSelector(reqs ...Requirement) *internalSelector {
	return &internalSelector{reqs: reqs}
}

func TestToString(t *testing.T) {
	var req Requirement
	toStringTests := []struct {
		In    *internalSelector
		Out   string
		Valid bool
	}{

		{newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("abc", "def"), t),
			getRequirement("y", selection.NotIn, sets.NewString("jkl"), t),
			getRequirement("z", selection.Exists, nil, t)),
			"x in (abc,def),y notin (jkl),z", true},
		{newInternalSelector(
			getRequirement("x", selection.NotIn, sets.NewString("abc", "def"), t),
			getRequirement("y", selection.NotEquals, sets.NewString("jkl"), t),
			getRequirement("z", selection.DoesNotExist, nil, t)),
			"x notin (abc,def),y!=jkl,!z", true},
		{newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("abc", "def"), t),
			req), // adding empty req for the trailing ','
			"x in (abc,def),", false},
		{newInternalSelector(
			getRequirement("x", selection.NotIn, sets.NewString("abc"), t),
			getRequirement("y", selection.In, sets.NewString("jkl", "mno"), t),
			getRequirement("z", selection.NotIn, sets.NewString(""), t)),
			"x notin (abc),y in (jkl,mno),z notin ()", true},
		{newInternalSelector(
			getRequirement("x", selection.Equals, sets.NewString("abc"), t),
			getRequirement("y", selection.DoubleEquals, sets.NewString("jkl"), t),
			getRequirement("z", selection.NotEquals, sets.NewString("a"), t),
			getRequirement("z", selection.Exists, nil, t)),
			"x=abc,y==jkl,z!=a,z", true},
		{newInternalSelector(
			getRequirement("x", selection.GreaterThan, sets.NewString("2"), t),
			getRequirement("y", selection.LessThan, sets.NewString("8"), t),
			getRequirement("z", selection.Exists, nil, t)),
			"x>2,y<8,z", true},
	}
	for _, ts := range toStringTests {
		if out := ts.In.String(); out == "" && ts.Valid {
			t.Errorf("%#v.String() => '%v' expected no error", ts.In, out)
		} else if out != ts.Out {
			t.Errorf("%#v.String() => '%v' want '%v'", ts.In, out, ts.Out)
		}
	}
}

func TestRequirementSelectorMatching(t *testing.T) {
	var req Requirement
	labelSelectorMatchingTests := []struct {
		Set   Set
		Sel   Selector
		Match bool
	}{
		{Set{"x": "foo", "y": "baz"}, newInternalSelector(
			req,
		), false},
		{Set{"x": "foo", "y": "baz"}, newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("foo"), t),
			getRequirement("y", selection.NotIn, sets.NewString("alpha"), t),
		), true},
		{Set{"x": "foo", "y": "baz"}, newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("foo"), t),
			getRequirement("y", selection.In, sets.NewString("alpha"), t),
		), false},
		{Set{"y": ""}, newInternalSelector(
			getRequirement("x", selection.NotIn, sets.NewString(""), t),
			getRequirement("y", selection.Exists, nil, t),
		), true},
		{Set{"y": ""}, newInternalSelector(
			getRequirement("x", selection.DoesNotExist, nil, t),
			getRequirement("y", selection.Exists, nil, t),
		), true},
		{Set{"y": ""}, newInternalSelector(
			getRequirement("x", selection.NotIn, sets.NewString(""), t),
			getRequirement("y", selection.DoesNotExist, nil, t),
		), false},
		{Set{"y": "baz"}, newInternalSelector(
			getRequirement("x", selection.In, sets.NewString(""), t),
		), false},
		{Set{"z": "2"}, newInternalSelector(
			getRequirement("z", selection.GreaterThan, sets.NewString("1"), t),
		), true},
		{Set{"z": "v2"}, newInternalSelector(
			getRequirement("z", selection.GreaterThan, sets.NewString("1"), t),
		), false},
	}
	for _, lsm := range labelSelectorMatchingTests {
		if match := lsm.Sel.Matches(lsm.Set); match != lsm.Match {
			t.Errorf("%+v.Matches(%#v) => %v, want %v", lsm.Sel, lsm.Set, match, lsm.Match)
		}
	}
}

func TestSetSelectorParser(t *testing.T) {
	setSelectorParserTests := []struct {
		In    string
		Out   Selector
		Match bool
		Valid bool
	}{
		{"", NewSelector(), true, true},
		{"\rx", newInternalSelector(
			getRequirement("x", selection.Exists, nil, t),
		), true, true},
		{"this-is-a-dns.domain.com/key-with-dash", newInternalSelector(
			getRequirement("this-is-a-dns.domain.com/key-with-dash", selection.Exists, nil, t),
		), true, true},
		{"this-is-another-dns.domain.com/key-with-dash in (so,what)", newInternalSelector(
			getRequirement("this-is-another-dns.domain.com/key-with-dash", selection.In, sets.NewString("so", "what"), t),
		), true, true},
		{"0.1.2.domain/99 notin (10.10.100.1, tick.tack.clock)", newInternalSelector(
			getRequirement("0.1.2.domain/99", selection.NotIn, sets.NewString("10.10.100.1", "tick.tack.clock"), t),
		), true, true},
		{"foo  in	 (abc)", newInternalSelector(
			getRequirement("foo", selection.In, sets.NewString("abc"), t),
		), true, true},
		{"x notin\n (abc)", newInternalSelector(
			getRequirement("x", selection.NotIn, sets.NewString("abc"), t),
		), true, true},
		{"x  notin	\t	(abc,def)", newInternalSelector(
			getRequirement("x", selection.NotIn, sets.NewString("abc", "def"), t),
		), true, true},
		{"x in (abc,def)", newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("abc", "def"), t),
		), true, true},
		{"x in (abc,)", newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("abc", ""), t),
		), true, true},
		{"x in (abc,abc)", newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("abc"), t),
		), true, true},
		{"x in ()", newInternalSelector(
			getRequirement("x", selection.In, sets.NewString(""), t),
		), true, true},
		{"x in (a,,)", newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("a", ""), t),
		), true, true},
		{"x in (a,,,)", newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("a", ""), t),
		), true, true},
		{"x in (a,,,,,,)", newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("a", ""), t),
		), true, true},
		{"x in (a,,a,,a,,a,,)", newInternalSelector(
			getRequirement("x", selection.In, sets.NewString("a", ""), t),
		), true, true},
		{"x notin (abc,,def),bar,z in (),w", newInternalSelector(
			getRequirement("bar", selection.Exists, nil, t),
			getRequirement("w", selection.Exists, nil, t),
			getRequirement("x", selection.NotIn, sets.NewString("abc", "", "def"), t),
			getRequirement("z", selection.In, sets.NewString(""), t),
		), true, true},
		{"x,y in (a)", newInternalSelector(
			getRequirement("y", selection.In, sets.NewString("a"), t),
			getRequirement("x", selection.Exists, nil, t),
		), false, true},
		{"x=a", newInternalSelector(
			getRequirement("x", selection.Equals, sets.NewString("a"), t),
		), true, true},
		{"x>1", newInternalSelector(
			getRequirement("x", selection.GreaterThan, sets.NewString("1"), t),
		), true, true},
		{"x<7", newInternalSelector(
			getRequirement("x", selection.LessThan, sets.NewString("7"), t),
		), true, true},
		{"x=a,y!=b", newInternalSelector(
			getRequirement("x", selection.Equals, sets.NewString("a"), t),
			getRequirement("y", selection.NotEquals, sets.NewString("b"), t),
		), true, true},
		{"x=a,y!=b,z in (h,i,j)", newInternalSelector(
			getRequirement("x", selection.Equals, sets.NewString("a"), t),
			getRequirement("y", selection.NotEquals, sets.NewString("b"), t),
			getRequirement("z", selection.In, sets.NewString("h", "i", "j"), t),
		), true, true},
		{"x=a||y=b", newInternalSelector(), false, false},
		{"x,,y", nil, true, false},
		{",x,y", nil, true, false},
		{"x nott in (y)", nil, true, false},
		{"x notin ( )", newInternalSelector(
			getRequirement("x", selection.NotIn, sets.NewString(""), t),
		), true, true},
		{"x notin (, a)", newInternalSelector(
			getRequirement("x", selection.NotIn, sets.NewString("", "a"), t),
		), true, true},
		{"a in (xyz),", nil, true, false},
		{"a in (xyz)b notin ()", nil, true, false},
		{"a ", newInternalSelector(
			getRequirement("a", selection.Exists, nil, t),
		), true, true},
		{"a in (x,y,notin, z,in)", newInternalSelector(
			getRequirement("a", selection.In, sets.NewString("in", "notin", "x", "y", "z"), t),
		), true, true}, // operator 'in' inside list of identifiers
		{"a in (xyz abc)", nil, false, false}, // no comma
		{"a notin(", nil, true, false},        // bad formed
		{"a (", nil, false, false},            // cpar
		{"(", nil, false, false},              // opar
	}

	for _, ssp := range setSelectorParserTests {
		if sel, err := Parse(ssp.In); err != nil && ssp.Valid {
			t.Errorf("Parse(%s) => %v expected no error", ssp.In, err)
		} else if err == nil && !ssp.Valid {
			t.Errorf("Parse(%s) => %+v expected error", ssp.In, sel)
		} else if ssp.Match && !reflect.DeepEqual(sel, ssp.Out) {
			t.Errorf("Parse(%s) => parse output '%#v' doesn't match '%#v' expected match", ssp.In, sel, ssp.Out)
		}
	}
}

func getRequirement(key string, op selection.Operator, vals sets.String, t *testing.T) Requirement {
	req, err := NewRequirement(key, op, vals.List())
	if err != nil {
		t.Errorf("NewRequirement(%v, %v, %v) resulted in error:%v", key, op, vals, err)
		return Requirement{}
	}
	return *req
}

func TestAdd(t *testing.T) {
	testCases := []struct {
		name        string
		sel         Selector
		key         string
		operator    selection.Operator
		values      []string
		refSelector Selector
	}{
		{
			"keyInOperator",
			newInternalSelector(),
			"key",
			selection.In,
			[]string{"value"},
			newInternalSelector(Requirement{"key", selection.In, []string{"value"}}),
		},
		{
			"keyEqualsOperator",
			newInternalSelector(Requirement{"key", selection.In, []string{"value"}}),
			"key2",
			selection.Equals,
			[]string{"value2"},
			newInternalSelector(
				Requirement{"key", selection.In, []string{"value"}},
				Requirement{"key2", selection.Equals, []string{"value2"}},
			),
		},
	}
	for _, ts := range testCases {
		req, err := NewRequirement(ts.key, ts.operator, ts.values)
		if err != nil {
			t.Errorf("%s - Unable to create labels.Requirement", ts.name)
		}
		ts.sel = ts.sel.Add(*req)
		if !reflect.DeepEqual(ts.sel, ts.refSelector) {
			t.Errorf("%s - Expected %v found %v", ts.name, ts.refSelector, ts.sel)
		}
	}
}

func TestSafeSort(t *testing.T) {
	tests := []struct {
		name   string
		in     []string
		inCopy []string
		want   []string
	}{
		{
			name:   "nil strings",
			in:     nil,
			inCopy: nil,
			want:   nil,
		},
		{
			name:   "ordered strings",
			in:     []string{"bar", "foo"},
			inCopy: []string{"bar", "foo"},
			want:   []string{"bar", "foo"},
		},
		{
			name:   "unordered strings",
			in:     []string{"foo", "bar"},
			inCopy: []string{"foo", "bar"},
			want:   []string{"bar", "foo"},
		},
		{
			name:   "duplicated strings",
			in:     []string{"foo", "bar", "foo", "bar"},
			inCopy: []string{"foo", "bar", "foo", "bar"},
			want:   []string{"bar", "bar", "foo", "foo"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := safeSort(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("safeSort() = %v, want %v", got, tt.want)
			}
			if !reflect.DeepEqual(tt.in, tt.inCopy) {
				t.Errorf("after safeSort(), input = %v, want %v", tt.in, tt.inCopy)
			}
		})
	}
}

func BenchmarkSelectorFromValidatedSet(b *testing.B) {
	set := map[string]string{
		"foo": "foo",
		"bar": "bar",
	}
	matchee := Set(map[string]string{
		"foo":   "foo",
		"bar":   "bar",
		"extra": "label",
	})

	for i := 0; i < b.N; i++ {
		s := SelectorFromValidatedSet(set)
		if s.Empty() {
			b.Errorf("Unexpected selector")
		}
		if !s.Matches(matchee) {
			b.Errorf("Unexpected match")
		}
	}
}

func BenchmarkSetSelector(b *testing.B) {
	set := map[string]string{
		"foo": "foo",
		"bar": "bar",
	}
	matchee := Set(map[string]string{
		"foo":   "foo",
		"bar":   "bar",
		"extra": "label",
	})

	for i := 0; i < b.N; i++ {
		s := ValidatedSetSelector(set)
		if s.Empty() {
			b.Errorf("Unexpected selector")
		}
		if !s.Matches(matchee) {
			b.Errorf("Unexpected match")
		}
	}
}

func TestSetSelectorString(t *testing.T) {
	cases := []struct {
		set Set
		out string
	}{
		{
			Set{},
			"",
		},
		{
			Set{"app": "foo"},
			"app=foo",
		},
		{
			Set{"app": "foo", "a": "b"},
			"a=b,app=foo",
		},
	}

	for _, tt := range cases {
		t.Run(tt.out, func(t *testing.T) {
			if got := ValidatedSetSelector(tt.set).String(); tt.out != got {
				t.Fatalf("expected %v, got %v", tt.out, got)
			}
		})
	}
}

func TestRequiresExactMatch(t *testing.T) {
	testCases := []struct {
		name          string
		sel           Selector
		label         string
		expectedFound bool
		expectedValue string
	}{
		{
			name:          "keyInOperatorExactMatch",
			sel:           newInternalSelector(Requirement{"key", selection.In, []string{"value"}}),
			label:         "key",
			expectedFound: true,
			expectedValue: "value",
		},
		{
			name:          "keyInOperatorNotExactMatch",
			sel:           newInternalSelector(Requirement{"key", selection.In, []string{"value", "value2"}}),
			label:         "key",
			expectedFound: false,
			expectedValue: "",
		},
		{
			name: "keyInOperatorNotExactMatch",
			sel: newInternalSelector(
				Requirement{"key", selection.In, []string{"value", "value1"}},
				Requirement{"key2", selection.In, []string{"value2"}},
			),
			label:         "key2",
			expectedFound: true,
			expectedValue: "value2",
		},
		{
			name:          "keyEqualOperatorExactMatch",
			sel:           newInternalSelector(Requirement{"key", selection.Equals, []string{"value"}}),
			label:         "key",
			expectedFound: true,
			expectedValue: "value",
		},
		{
			name:          "keyDoubleEqualOperatorExactMatch",
			sel:           newInternalSelector(Requirement{"key", selection.DoubleEquals, []string{"value"}}),
			label:         "key",
			expectedFound: true,
			expectedValue: "value",
		},
		{
			name:          "keyNotEqualOperatorExactMatch",
			sel:           newInternalSelector(Requirement{"key", selection.NotEquals, []string{"value"}}),
			label:         "key",
			expectedFound: false,
			expectedValue: "",
		},
		{
			name: "keyEqualOperatorExactMatchFirst",
			sel: newInternalSelector(
				Requirement{"key", selection.In, []string{"value"}},
				Requirement{"key2", selection.In, []string{"value2"}},
			),
			label:         "key",
			expectedFound: true,
			expectedValue: "value",
		},
	}
	for _, ts := range testCases {
		t.Run(ts.name, func(t *testing.T) {
			value, found := ts.sel.RequiresExactMatch(ts.label)
			if found != ts.expectedFound {
				t.Errorf("Expected match %v, found %v", ts.expectedFound, found)
			}
			if found && value != ts.expectedValue {
				t.Errorf("Expected value %v, found %v", ts.expectedValue, value)
			}

		})
	}
}

func TestValidatedSelectorFromSet(t *testing.T) {
	tests := []struct {
		name             string
		input            Set
		expectedSelector *internalSelector
		expectedError    field.ErrorList
	}{
		{
			name:  "Simple Set, no error",
			input: Set{"key": "val"},
			expectedSelector: newInternalSelector(
				Requirement{
					key:       "key",
					operator:  selection.Equals,
					strValues: []string{"val"},
				},
			),
		},
		{
			name:  "Invalid Set, value too long",
			input: Set{"Key": "axahm2EJ8Phiephe2eixohbee9eGeiyees1thuozi1xoh0GiuH3diewi8iem7Nui"},
			expectedError: field.ErrorList{
				&field.Error{
					Type:     field.ErrorTypeInvalid,
					Field:    "values[0][Key]",
					BadValue: "axahm2EJ8Phiephe2eixohbee9eGeiyees1thuozi1xoh0GiuH3diewi8iem7Nui",
				},
			},
		},
	}

	for _, tc := range tests {
		selector, err := ValidatedSelectorFromSet(tc.input)
		if diff := cmp.Diff(tc.expectedError.ToAggregate(), err, ignoreDetail); diff != "" {
			t.Errorf("ValidatedSelectorFromSet %#v returned unexpected error (-want,+got):\n%s", tc.name, diff)
		}
		if err == nil {
			if diff := cmp.Diff(tc.expectedSelector, selector); diff != "" {
				t.Errorf("ValidatedSelectorFromSet %#v returned unexpected selector (-want,+got):\n%s", tc.name, diff)
			}
		}
	}
}

func BenchmarkRequirementString(b *testing.B) {
	r := Requirement{
		key:      "environment",
		operator: selection.NotIn,
		strValues: []string{
			"dev",
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if r.String() != "environment notin (dev)" {
			b.Errorf("Unexpected Requirement string")
		}
	}
}

func BenchmarkRequirementMatches(b *testing.B) {
	r := Requirement{
		key:      "environment",
		operator: selection.NotIn,
		strValues: []string{
			"dev",
		},
	}
	labels := Set(map[string]string{
		"key":         "value",
		"environment": "dev",
	})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Matches(labels)
	}
}

func TestRequirementEqual(t *testing.T) {
	tests := []struct {
		name string
		x, y *Requirement
		want bool
	}{
		{
			name: "same requirements should be equal",
			x: &Requirement{
				key:       "key",
				operator:  selection.Equals,
				strValues: []string{"foo", "bar"},
			},
			y: &Requirement{
				key:       "key",
				operator:  selection.Equals,
				strValues: []string{"foo", "bar"},
			},
			want: true,
		},
		{
			name: "requirements with different keys should not be equal",
			x: &Requirement{
				key:       "key1",
				operator:  selection.Equals,
				strValues: []string{"foo", "bar"},
			},
			y: &Requirement{
				key:       "key2",
				operator:  selection.Equals,
				strValues: []string{"foo", "bar"},
			},
			want: false,
		},
		{
			name: "requirements with different operators should not be equal",
			x: &Requirement{
				key:       "key",
				operator:  selection.Equals,
				strValues: []string{"foo", "bar"},
			},
			y: &Requirement{
				key:       "key",
				operator:  selection.In,
				strValues: []string{"foo", "bar"},
			},
			want: false,
		},
		{
			name: "requirements with different values should not be equal",
			x: &Requirement{
				key:       "key",
				operator:  selection.Equals,
				strValues: []string{"foo", "bar"},
			},
			y: &Requirement{
				key:       "key",
				operator:  selection.Equals,
				strValues: []string{"foobar"},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cmp.Equal(tt.x, tt.y); got != tt.want {
				t.Errorf("cmp.Equal() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMatchesNothing(t *testing.T) {
	tests := []struct {
		name          string
		selector      string
		set           map[string]string
		labelSelector Selector
		want          bool
	}{
		{
			name:          "MatchNothing should match Nothing()",
			labelSelector: Nothing(),
			want:          true,
		},
		{
			name:          "MatchNothing should match sharedNothingSelector",
			labelSelector: sharedNothingSelector,
			want:          true,
		},
		{
			name:          "MatchNothing should not match Everything()",
			labelSelector: Everything(),
			want:          false,
		},
		{
			name:          "MatchNothing should not match sharedEverythingSelector",
			labelSelector: sharedEverythingSelector,
			want:          false,
		},
		{
			name: "MatchNothing should not match empty set",
			set:  map[string]string{},
			want: false,
		},
		{
			name: "MatchNothing should not match non-empty set",
			set:  map[string]string{"key": "value"},
			want: false,
		},
		{
			name:     "MatchNothing should not match empty selector",
			selector: "",
			want:     false,
		},
		{
			name:     "MatchNothing should not match non-empty selector - exists",
			selector: "a",
			want:     false,
		},
		{
			name:     "MatchNothing should not match non-empty selector - not exists",
			selector: "!a",
			want:     false,
		},
		{
			name:     "MatchNothing should not match non-empty selector - equals",
			selector: "a=b",
			want:     false,
		},
		{
			name:     "MatchNothing should not match non-empty selector - not equals",
			selector: "a!=b",
			want:     false,
		},
		{
			name:     "MatchNothing should not match non-empty selector - in",
			selector: "a in (b)",
			want:     false,
		},
		{
			name:     "MatchNothing should not match non-empty selector - notin",
			selector: "a notin (b)",
			want:     false,
		},
		{
			name:     "MatchNothing should not match non-empty selector - conflict exists and not exists",
			selector: "a,!a",
			want:     false,
		},
		{
			name:     "MatchNothing should not match non-empty selector - conflict equals and not equals",
			selector: "a=b,a!=b",
			want:     false,
		},
		{
			name:     "MatchNothing should not match non-empty selector - conflict in and notin",
			selector: "a in (b),a notin (b)",
			want:     false,
		},
	}

	for i := 0; i < len(tests); i++ {
		if tests[i].labelSelector != nil {
			expectMatchNothing(t, tests[i].labelSelector, tests[i].want)
		} else if tests[i].set != nil {
			expectMatchNothing(t, SelectorFromSet(tests[i].set), tests[i].want)
		} else {
			selector, err := Parse(tests[i].selector)
			if err != nil {
				t.Errorf("Unable to parse %v as a selector.\n", selector)
			}
			expectMatchNothing(t, selector, tests[i].want)
		}
	}
}

func expectMatchNothing(t *testing.T, selector Selector, want bool) {
	if MatchesNothing(selector) != want {
		t.Errorf("Wanted %s to MatchNothing '%t', but it did not.\n", selector, want)
	}
}

func TestKVSet(t *testing.T) {
	var nilKV *KVSet
	if nilKV.Has("a") || nilKV.Get("a") != "" || nilKV.String() != "" {
		t.Fatalf("nil KVSet should behave as empty")
	}
	if _, ok := nilKV.Lookup("a"); ok {
		t.Fatalf("nil KVSet Lookup should return false")
	}

	empty := NewKVSet(nil)
	if empty != NewKVSet(map[string]string{}) {
		t.Fatalf("empty KVSets should share singleton")
	}

	kvs := NewKVSet(map[string]string{"app": "web", "env": "prod", "empty": ""})
	if !kvs.Has("app") || !kvs.Has("empty") || kvs.Has("missing") {
		t.Fatalf("unexpected Has results")
	}
	if kvs.Get("app") != "web" || kvs.Get("empty") != "" || kvs.Get("missing") != "" {
		t.Fatalf("unexpected Get results")
	}
	if v, ok := kvs.Lookup("empty"); !ok || v != "" {
		t.Fatalf("Lookup(empty) = (%q, %v), want (\"\", true)", v, ok)
	}
	if got := kvs.String(); got != "app=web,empty=,env=prod" {
		t.Fatalf("String() = %q, want %q", got, "app=web,empty=,env=prod")
	}
}

func TestCompiledSelectorEquivalence(t *testing.T) {
	candidates := []Set{
		nil,
		{},
		{"app": "web", "env": "prod", "tier": "frontend", "replicas": "5"},
		{"app": "web", "env": "staging", "tier": "backend", "replicas": "1"},
		{"app": "api", "env": "prod", "deprecated": "true", "replicas": "10"},
		{"app": "web", "env": "", "replicas": "not-an-int"},
		{"app": "web", "env": "v15"},
	}

	largeInVals := make([]string, 32)
	for i := range largeInVals {
		largeInVals[i] = fmt.Sprintf("v%02d", i)
	}
	largeInSel := fmt.Sprintf("app=web,env in (%s)", strings.Join(largeInVals, ","))
	largeNotInSel := fmt.Sprintf("app=web,env notin (%s)", strings.Join(largeInVals, ","))

	selectors := []string{
		"",
		"app=web",
		"app==web,env=prod",
		"app=web,app=api",  // conflicting equalities
		"app=web,app=web",  // duplicate equalities
		"app=web,app!=web", // contradiction
		"app,!app",         // contradiction
		"env in (prod,staging),env in (staging,dev)",
		"env in (prod,staging),env notin (staging)",
		"env in (prod),env notin (prod)", // contradiction
		"env in ()",                      // empty string value
		"env notin ()",                   // exclude empty string
		"app,!deprecated,tier in (frontend,backend),env notin (dev)",
		"replicas>2,replicas<10",
		"!replicas,replicas>2", // numeric + DoesNotExist contradiction
		"app=web,replicas>2",
		largeInSel,
		largeNotInSel,
	}

	for _, expr := range selectors {
		t.Run(expr, func(t *testing.T) {
			sel, err := Parse(expr)
			if err != nil {
				t.Fatalf("Parse(%q) failed: %v", expr, err)
			}
			// Reference selector with its raw requirements evaluated directly.
			reqs, _ := sel.Requirements()

			for _, cand := range candidates {
				want := true
				for i := range reqs {
					if !reqs[i].Matches(cand) {
						want = false
						break
					}
				}

				kvCand := NewKVSet(cand)

				// Fresh selector: exercises uncompiled Set path (calls 1..compileAfterUses-1)
				// and compiled Set MatchLookup path (call >= compileAfterUses).
				freshSel, _ := Parse(expr)
				for call := 0; call < compileAfterUses+2; call++ {
					if got := freshSel.Matches(cand); got != want {
						t.Fatalf("call %d Set.Matches(%v) = %v, want %v", call, cand, got, want)
					}
				}

				// Compiled KVSet fast path.
				if got := sel.Matches(kvCand); got != want {
					t.Fatalf("KVSet.Matches(%v) = %v, want %v", cand, got, want)
				}
			}
		})
	}
}

func TestSelectorConcurrentMatches(t *testing.T) {
	sel, err := Parse("app=web,env in (prod,staging),!deprecated,replicas>1")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	uncompiledCopy := sel.DeepCopySelector()

	hitSet := Set{"app": "web", "env": "prod", "replicas": "3"}
	missSet := Set{"app": "api", "env": "prod", "replicas": "3"}
	hitKV := NewKVSet(hitSet)
	missKV := NewKVSet(missSet)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				if !sel.Matches(hitSet) || sel.Matches(missSet) {
					t.Errorf("unexpected Set match result")
				}
				if !sel.Matches(hitKV) || sel.Matches(missKV) {
					t.Errorf("unexpected KVSet match result")
				}
			}
		}()
	}
	wg.Wait()

	// Compilation state must not affect cmp.Equal between selectors.
	if diff := cmp.Diff(uncompiledCopy, sel); diff != "" {
		t.Fatalf("cmp.Diff(uncompiled, compiled) mismatch:\n%s", diff)
	}
}

func BenchmarkSelectorMatches(b *testing.B) {
	podLabels := make(Set, 16)
	for i := range 14 {
		podLabels[fmt.Sprintf("label-%02d", i)] = fmt.Sprintf("val-%02d", i)
	}
	podLabels["app"] = "web"
	podLabels["env"] = "prod"
	podKV := NewKVSet(podLabels)

	missLabels := make(Set, 16)
	for k, v := range podLabels {
		missLabels[k] = v
	}
	missLabels["app"] = "api"
	missKV := NewKVSet(missLabels)

	eqSel, _ := Parse("app=web,env=prod")
	mixedSel, _ := Parse("app=web,env in (prod,staging),label-00,!deprecated")

	largeVals := make([]string, 32)
	for i := range largeVals {
		largeVals[i] = fmt.Sprintf("v%02d", i)
	}
	largeVals[31] = "prod"
	largeInSel, _ := Parse(fmt.Sprintf("app=web,env in (%s)", strings.Join(largeVals, ",")))

	// Realistic DNS-prefixed Kubernetes label keys (22-37 bytes).
	dnsLabels := make(Set, 16)
	for i := range 12 {
		dnsLabels[fmt.Sprintf("example.kubernetes.io/label-%02d", i)] = fmt.Sprintf("val-%02d", i)
	}
	dnsLabels["app.kubernetes.io/name"] = "web"
	dnsLabels["app.kubernetes.io/component"] = "frontend"
	dnsLabels["topology.kubernetes.io/zone"] = "us-west1-a"
	dnsLabels["kubernetes.io/hostname"] = "node-01"
	dnsKV := NewKVSet(dnsLabels)

	dnsMissLabels := make(Set, 16)
	for k, v := range dnsLabels {
		dnsMissLabels[k] = v
	}
	delete(dnsMissLabels, "topology.kubernetes.io/zone")
	dnsMissKV := NewKVSet(dnsMissLabels)

	dnsMixedSel, _ := Parse("app.kubernetes.io/name=web,topology.kubernetes.io/zone in (us-west1-a,us-west1-b),kubernetes.io/hostname,!node-role.kubernetes.io/control-plane")
	dnsExistsSel, _ := Parse("kubernetes.io/hostname,topology.kubernetes.io/zone,!node-role.kubernetes.io/control-plane")

	cases := []struct {
		name string
		sel  Selector
		ls   Labels
		want bool
	}{
		{"EqHit/Set", eqSel, podLabels, true},
		{"EqHit/KVSet", eqSel, podKV, true},
		{"EqMiss/Set", eqSel, missLabels, false},
		{"EqMiss/KVSet", eqSel, missKV, false},
		{"MixedHit/Set", mixedSel, podLabels, true},
		{"MixedHit/KVSet", mixedSel, podKV, true},
		{"MixedMiss/Set", mixedSel, missLabels, false},
		{"MixedMiss/KVSet", mixedSel, missKV, false},
		{"LargeInHit/Set", largeInSel, podLabels, true},
		{"LargeInHit/KVSet", largeInSel, podKV, true},
		{"DNSMixedHit/Set", dnsMixedSel, dnsLabels, true},
		{"DNSMixedHit/KVSet", dnsMixedSel, dnsKV, true},
		{"DNSMixedMiss/Set", dnsMixedSel, dnsMissLabels, false},
		{"DNSMixedMiss/KVSet", dnsMixedSel, dnsMissKV, false},
		{"DNSExistsHit/Set", dnsExistsSel, dnsLabels, true},
		{"DNSExistsHit/KVSet", dnsExistsSel, dnsKV, true},
		{"DNSExistsMiss/Set", dnsExistsSel, dnsMissLabels, false},
		{"DNSExistsMiss/KVSet", dnsExistsSel, dnsMissKV, false},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			// Warm up lazy compilation before timing steady-state matching.
			for range compileAfterUses {
				tc.sel.Matches(tc.ls)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if got := tc.sel.Matches(tc.ls); got != tc.want {
					b.Fatalf("Matches() = %v, want %v", got, tc.want)
				}
			}
		})
	}
}
