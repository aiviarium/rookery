package conform

import (
	"reflect"
	"slices"

	"github.com/aiviarium/sparrow/go/viewsiface"
)

// Each calls f for every value of type T that a view, or any value of
// sparrow.views, holds, wherever: an element in a body, a tab, a pane, a menu,
// what a show draws for each item or a form's result, a call of an element,
// a form's load or an action's undo, a link of an element, a command's
// follow-up or a collection's entries. The elements are visited as they are
// written, each before what it holds; an element is visited as its variant
// only, so a view's links are those it writes, not the empty ones of the
// variants it is not.
func Each[T any](v any, f func(*T)) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer {
		panic("conform.Each: the view must be a pointer")
	}
	walk(rv, func(x reflect.Value) {
		if x.Type() == reflect.TypeFor[T]() {
			f(x.Addr().Interface().(*T))
		}
	})
}

var (
	elementType  = reflect.TypeFor[viewsiface.Element]()
	elementsType = reflect.TypeFor[[]viewsiface.Element]()
)

// WithoutElements drops the elements of the view for which drop answers
// true, wherever they stand, and what they hold with them.
func WithoutElements(v *viewsiface.View, drop func(*viewsiface.Element) bool) {
	walk(reflect.ValueOf(v), func(x reflect.Value) {
		if x.Type() == elementsType {
			x.Set(reflect.ValueOf(slices.DeleteFunc(x.Interface().([]viewsiface.Element), func(e viewsiface.Element) bool { return drop(&e) })))
		}
	})
}

// walk calls visit for each addressable value v holds, containers before
// what they hold, and an element before its variant. A slice is visited
// before its items, so visit may replace it.
func walk(v reflect.Value, visit func(reflect.Value)) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			walk(v.Elem(), visit)
		}
		return
	case reflect.Slice:
		visit(v)
		for i := range v.Len() {
			walk(v.Index(i), visit)
		}
		return
	case reflect.Struct:
		visit(v)
		if v.Type() == elementType {
			// Only the variant the element is: the others are empty.
			if x := v.Addr().Interface().(*viewsiface.Element).Variant(); x != nil {
				walk(reflect.ValueOf(x), visit)
			}
			return
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				walk(v.Field(i), visit)
			}
		}
	}
}
