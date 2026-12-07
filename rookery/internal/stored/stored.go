// Package stored keeps the domain's records in the platform's storage as
// structured values, not JSON text: a struct is a map by its fields' JSON
// names, and every field keeps its type (integers, floats, times, bytes,
// UUIDs, and the values of a map[string]any as they came in), so what is
// read back is what was written.
package stored

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/rk"
)

// Records are the records of one storage namespace, global scope.
type Records struct {
	Storage   rk.Storage
	Namespace string
}

func (r Records) key(k string) rk.StorageKey {
	return rk.StorageKey{Namespace: r.Namespace, Scope: rk.StorageGlobal, Key: k}
}

// Get reads a record into out; the entry is nil when there is none.
func (r Records) Get(ctx context.Context, key string, out any) (*rk.Entry, error) {
	e, err := r.Storage.Get(ctx, r.key(key))
	if err != nil || e == nil {
		return e, err
	}
	if err := Decode(e.Value, out); err != nil {
		return nil, fmt.Errorf("%s/%s: %w", r.Namespace, key, err)
	}
	return e, nil
}

// Put writes a record, under rk.Storage.Set's ifRevision rule.
func (r Records) Put(ctx context.Context, key string, v any, ifRevision *uint64) error {
	val, err := Encode(v)
	if err != nil {
		return fmt.Errorf("%s/%s: %w", r.Namespace, key, err)
	}
	_, err = r.Storage.Set(ctx, r.key(key), val, ifRevision)
	return err
}

// Update is one record of Records.PutMany.
type Update struct {
	Key        string
	Value      any
	IfRevision *uint64
}

// PutMany writes records together, in one transaction: none is written
// when one fails, each under its own ifRevision rule.
func (r Records) PutMany(ctx context.Context, updates []Update) error {
	sets := make([]rk.StorageSet, len(updates))
	for i, u := range updates {
		val, err := Encode(u.Value)
		if err != nil {
			return fmt.Errorf("%s/%s: %w", r.Namespace, u.Key, err)
		}
		sets[i] = rk.StorageSet{Key: r.key(u.Key), Value: val, IfRevision: u.IfRevision}
	}
	_, err := r.Storage.SetMany(ctx, sets)
	return err
}

// Delete removes a record, if there is one.
func (r Records) Delete(ctx context.Context, key string) error {
	_, err := r.Storage.Delete(ctx, r.key(key), nil)
	return err
}

// List reads every record whose key starts with prefix, in key order.
func List[T any](ctx context.Context, r Records, prefix string) ([]T, error) {
	var out []T
	after := ""
	for {
		es, next, err := r.Storage.List(ctx, rk.StorageList{Namespace: r.Namespace, Scope: rk.StorageGlobal, Prefix: prefix, After: after, Limit: 1000})
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			var v T
			if err := Decode(e.Value, &v); err != nil {
				return nil, fmt.Errorf("%s/%s: %w", r.Namespace, e.Key, err)
			}
			out = append(out, v)
		}
		if next == "" {
			return out, nil
		}
		after = next
	}
}

var (
	timeType  = reflect.TypeFor[time.Time]()
	bytesType = reflect.TypeFor[[]byte]()
)

// Encode turns a Go value into a stored value.
func Encode(v any) (rk.Value, error) { return enc(reflect.ValueOf(v)) }

func enc(v reflect.Value) (rk.Value, error) {
	if !v.IsValid() {
		return nil, nil
	}
	if v.Type() == timeType {
		return v.Interface().(time.Time).UTC(), nil
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return nil, nil
		}
		return enc(v.Elem())
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.String:
		return v.String(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint(), nil
	case reflect.Float32, reflect.Float64:
		return v.Float(), nil
	case reflect.Array:
		if v.Len() == 16 && v.Type().Elem().Kind() == reflect.Uint8 {
			var u rk.UUID
			reflect.Copy(reflect.ValueOf(&u).Elem(), v)
			return u, nil
		}
	case reflect.Slice:
		if v.IsNil() {
			return nil, nil
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return append([]byte{}, v.Bytes()...), nil
		}
		out := make([]any, v.Len())
		for i := range out {
			x, err := enc(v.Index(i))
			if err != nil {
				return nil, err
			}
			out[i] = x
		}
		return out, nil
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			break
		}
		if v.IsNil() {
			return nil, nil
		}
		out := make(map[string]any, v.Len())
		for it := v.MapRange(); it.Next(); {
			x, err := enc(it.Value())
			if err != nil {
				return nil, err
			}
			out[it.Key().String()] = x
		}
		return out, nil
	case reflect.Struct:
		out := map[string]any{}
		for _, f := range fields(v.Type()) {
			fv := v.Field(f.index)
			if f.omitEmpty && empty(fv) || (fv.Kind() == reflect.Pointer && fv.IsNil()) {
				continue
			}
			x, err := enc(fv)
			if err != nil {
				return nil, err
			}
			out[f.name] = x
		}
		return out, nil
	}
	return nil, fmt.Errorf("stored: a %s cannot be stored", v.Type())
}

type field struct {
	name      string
	index     int
	omitEmpty bool
}

// fields are a struct's exported fields by their JSON names.
func fields(t reflect.Type) []field {
	var out []field
	for i := range t.NumField() {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		name, opts, _ := strings.Cut(sf.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = sf.Name
		}
		out = append(out, field{name: name, index: i, omitEmpty: strings.Contains(opts, "omitempty")})
	}
	return out
}

func empty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Slice, reflect.Map, reflect.String:
		return v.Len() == 0
	}
	return v.IsZero()
}

// Decode reads a stored value into out, a pointer.
func Decode(v rk.Value, out any) error {
	p := reflect.ValueOf(out)
	if p.Kind() != reflect.Pointer || p.IsNil() {
		return fmt.Errorf("stored: decoding into a %T, not a pointer", out)
	}
	return dec(v, p.Elem())
}

func dec(v any, dst reflect.Value) error {
	if v == nil {
		dst.SetZero()
		return nil
	}
	bad := func() error { return fmt.Errorf("stored: a %T does not fit a %s", v, dst.Type()) }
	if dst.Type() == timeType {
		t, ok := v.(time.Time)
		if !ok {
			return bad()
		}
		dst.Set(reflect.ValueOf(t))
		return nil
	}
	switch dst.Kind() {
	case reflect.Interface:
		dst.Set(reflect.ValueOf(v))
		return nil
	case reflect.Pointer:
		e := reflect.New(dst.Type().Elem())
		if err := dec(v, e.Elem()); err != nil {
			return err
		}
		dst.Set(e)
		return nil
	case reflect.Bool:
		b, ok := v.(bool)
		if !ok {
			return bad()
		}
		dst.SetBool(b)
		return nil
	case reflect.String:
		s, ok := v.(string)
		if !ok {
			return bad()
		}
		dst.SetString(s)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		var i int64
		switch x := v.(type) {
		case int64:
			i = x
		case uint64:
			i = int64(x)
			if i < 0 {
				return bad()
			}
		default:
			return bad()
		}
		if dst.OverflowInt(i) {
			return bad()
		}
		dst.SetInt(i)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		var u uint64
		switch x := v.(type) {
		case int64:
			if x < 0 {
				return bad()
			}
			u = uint64(x)
		case uint64:
			u = x
		default:
			return bad()
		}
		if dst.OverflowUint(u) {
			return bad()
		}
		dst.SetUint(u)
		return nil
	case reflect.Float32, reflect.Float64:
		switch x := v.(type) {
		case float64:
			dst.SetFloat(x)
		case int64:
			dst.SetFloat(float64(x))
		default:
			return bad()
		}
		return nil
	case reflect.Array:
		u, ok := v.(rk.UUID)
		if !ok || dst.Len() != 16 || dst.Type().Elem().Kind() != reflect.Uint8 {
			return bad()
		}
		reflect.Copy(dst, reflect.ValueOf(u[:]))
		return nil
	case reflect.Slice:
		if dst.Type() == bytesType || dst.Type().Elem().Kind() == reflect.Uint8 {
			b, ok := v.([]byte)
			if !ok {
				return bad()
			}
			dst.SetBytes(append([]byte{}, b...))
			return nil
		}
		l, ok := v.([]any)
		if !ok {
			return bad()
		}
		s := reflect.MakeSlice(dst.Type(), len(l), len(l))
		for i, x := range l {
			if err := dec(x, s.Index(i)); err != nil {
				return err
			}
		}
		dst.Set(s)
		return nil
	case reflect.Map:
		m, ok := v.(map[string]any)
		if !ok || dst.Type().Key().Kind() != reflect.String {
			return bad()
		}
		out := reflect.MakeMapWithSize(dst.Type(), len(m))
		for k, x := range m {
			e := reflect.New(dst.Type().Elem()).Elem()
			if err := dec(x, e); err != nil {
				return err
			}
			out.SetMapIndex(reflect.ValueOf(k).Convert(dst.Type().Key()), e)
		}
		dst.Set(out)
		return nil
	case reflect.Struct:
		m, ok := v.(map[string]any)
		if !ok {
			return bad()
		}
		for _, f := range fields(dst.Type()) {
			if err := dec(m[f.name], dst.Field(f.index)); err != nil {
				return fmt.Errorf("%s: %w", f.name, err)
			}
		}
		return nil
	}
	return bad()
}
