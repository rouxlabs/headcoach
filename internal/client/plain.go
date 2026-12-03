package client

import (
	"reflect"

	"github.com/rouxlabs/headcoach/internal/tmux"
)

// plain takes the control characters out of every string in a decoded answer: a title or an agent's
// words reach your terminal, where an escape sequence could rewrite the screen or the clipboard.
func plain(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(tmux.Plain(v.String()))
		}
	case reflect.Pointer:
		if !v.IsNil() {
			plain(v.Elem())
		}
	case reflect.Interface:
		// What an interface holds cannot be changed in place: it gets a cleaned copy.
		if !v.IsNil() && v.CanSet() {
			inner := reflect.New(v.Elem().Type()).Elem()
			inner.Set(v.Elem())
			plain(inner)
			v.Set(inner)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				plain(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			plain(v.Index(i))
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			value := reflect.New(v.Type().Elem()).Elem()
			value.Set(it.Value())
			plain(value)
			v.SetMapIndex(it.Key(), value)
		}
	}
}
