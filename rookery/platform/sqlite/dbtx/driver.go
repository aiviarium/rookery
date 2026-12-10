package dbtx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"

	modernc "modernc.org/sqlite"
)

// The SQLite driver accepts the values pg/data passes: [16]byte ids,
// time.Time as Unix microseconds, and slices and maps as JSON.
func init() {
	d := &modernc.Driver{}
	d.MustRegisterScalarFunction("now", 0, func(*modernc.FunctionContext, []driver.Value) (driver.Value, error) {
		return time.Now().UTC().UnixMicro(), nil
	})
	d.MustRegisterScalarFunction("starts_with", 2, func(_ *modernc.FunctionContext, a []driver.Value) (driver.Value, error) {
		s, _ := a[0].(string)
		p, _ := a[1].(string)
		if strings.HasPrefix(s, p) {
			return int64(1), nil
		}
		return int64(0), nil
	})
	sql.Register("sqlite-rookery", convDriver{d})
}

type convDriver struct{ inner driver.Driver }

func (d convDriver) Open(name string) (driver.Conn, error) {
	c, err := d.inner.Open(name)
	if err != nil {
		return nil, err
	}
	return convConn{c}, nil
}

type convConn struct{ driver.Conn }

func (c convConn) Prepare(q string) (driver.Stmt, error) {
	s, err := c.Conn.Prepare(rewrite(q))
	if err != nil {
		return nil, err
	}
	return convStmt{s}, nil
}

func (c convConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c convConn) Close() error { return c.Conn.Close() }

func (c convConn) CheckNamedValue(n *driver.NamedValue) error {
	v, err := convert(n.Value)
	if err != nil {
		return err
	}
	n.Value = v
	return nil
}

func (c convConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	q = rewrite(q)
	if x, ok := c.Conn.(driver.ExecerContext); ok {
		return x.ExecContext(ctx, q, args)
	}
	return execFallback(ctx, c.Conn, q, args)
}

func (c convConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	q = rewrite(q)
	if x, ok := c.Conn.(driver.QueryerContext); ok {
		return x.QueryContext(ctx, q, args)
	}
	return queryFallback(ctx, c.Conn, q, args)
}

func (c convConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	if x, ok := c.Conn.(driver.ConnBeginTx); ok {
		tx, err := x.BeginTx(ctx, o)
		if err != nil {
			return nil, err
		}
		return convTx{tx}, nil
	}
	return nil, driver.ErrSkip
}

type convTx struct{ driver.Tx }

func (t convTx) CheckNamedValue(n *driver.NamedValue) error {
	v, err := convert(n.Value)
	if err != nil {
		return err
	}
	n.Value = v
	return nil
}

func (t convTx) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if x, ok := t.Tx.(driver.ExecerContext); ok {
		return x.ExecContext(ctx, rewrite(q), args)
	}
	return execFallback(ctx, t.prepareConn(), q, args)
}

func (t convTx) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if x, ok := t.Tx.(driver.QueryerContext); ok {
		return x.QueryContext(ctx, rewrite(q), args)
	}
	return queryFallback(ctx, t.prepareConn(), q, args)
}

func (t convTx) prepareConn() driver.Conn {
	if c, ok := t.Tx.(interface{ Conn() driver.Conn }); ok {
		return c.Conn()
	}
	return nil
}

func (c convConn) Ping(ctx context.Context) error {
	if x, ok := c.Conn.(driver.Pinger); ok {
		return x.Ping(ctx)
	}
	return nil
}

type convStmt struct{ driver.Stmt }

func (s convStmt) CheckNamedValue(n *driver.NamedValue) error {
	v, err := convert(n.Value)
	if err != nil {
		return err
	}
	n.Value = v
	return nil
}

func (s convStmt) Exec(args []driver.Value) (driver.Result, error) {
	nv := make([]driver.NamedValue, len(args))
	for i, v := range args {
		c, err := convert(v)
		if err != nil {
			return nil, err
		}
		nv[i] = driver.NamedValue{Ordinal: i + 1, Value: c}
	}
	return s.ExecContext(context.Background(), nv)
}

func (s convStmt) Query(args []driver.Value) (driver.Rows, error) {
	nv := make([]driver.NamedValue, len(args))
	for i, v := range args {
		c, err := convert(v)
		if err != nil {
			return nil, err
		}
		nv[i] = driver.NamedValue{Ordinal: i + 1, Value: c}
	}
	return s.QueryContext(context.Background(), nv)
}

func (s convStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	if x, ok := s.Stmt.(driver.StmtExecContext); ok {
		return x.ExecContext(ctx, args)
	}
	return nil, driver.ErrSkip
}

func (s convStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	if x, ok := s.Stmt.(driver.StmtQueryContext); ok {
		return x.QueryContext(ctx, args)
	}
	return nil, driver.ErrSkip
}

func execFallback(ctx context.Context, c driver.Conn, q string, args []driver.NamedValue) (driver.Result, error) {
	s, err := c.Prepare(q)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if x, ok := s.(driver.StmtExecContext); ok {
		return x.ExecContext(ctx, args)
	}
	return nil, driver.ErrSkip
}

func queryFallback(ctx context.Context, c driver.Conn, q string, args []driver.NamedValue) (driver.Rows, error) {
	s, err := c.Prepare(q)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if x, ok := s.(driver.StmtQueryContext); ok {
		return x.QueryContext(ctx, args)
	}
	return nil, driver.ErrSkip
}

func convert(v any) (any, error) {
	switch x := v.(type) {
	case nil, int64, float64, bool, string, []byte:
		return x, nil
	case int:
		return int64(x), nil
	case int32:
		return int64(x), nil
	case uint:
		return int64(x), nil
	case uint64:
		return int64(x), nil
	case float32:
		return float64(x), nil
	case time.Time:
		return x.UTC().UnixMicro(), nil
	case *time.Time:
		if x == nil {
			return nil, nil
		}
		return x.UTC().UnixMicro(), nil
	}
	if v == nil {
		return nil, nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil
		}
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.Array && rv.Len() == 16 && rv.Type().Elem().Kind() == reflect.Uint8 {
		b := make([]byte, 16)
		reflect.Copy(reflect.ValueOf(b), rv)
		return b, nil
	}
	switch rv.Kind() {
	case reflect.String:
		return rv.String(), nil
	case reflect.Bool:
		if rv.Bool() {
			return int64(1), nil
		}
		return int64(0), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint()), nil
	case reflect.Float32, reflect.Float64:
		return rv.Float(), nil
	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return rv.Bytes(), nil
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("sqlite: %T: %w", v, err)
		}
		return string(b), nil
	case reflect.Map, reflect.Struct:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("sqlite: %T: %w", v, err)
		}
		return string(b), nil
	}
	return v, nil
}

var (
	castRE = regexp.MustCompile(`::[A-Za-z_][A-Za-z0-9_\[\]]*`)
	qualRE = regexp.MustCompile(`"([A-Za-z0-9_]+)"\."([A-Za-z0-9_]+)"`)
)

// rewrite maps the Postgres-shaped SQL of pg/data to SQLite: no schemas,
// no casts, in-process now, and no row locks.
func rewrite(q string) string {
	q = strings.ReplaceAll(q, "rookery.", "")
	q = castRE.ReplaceAllString(q, "")
	q = qualRE.ReplaceAllString(q, `"${1}__${2}"`)
	q = strings.ReplaceAll(q, "COLLATE \"C\"", "")
	q = strings.ReplaceAll(q, "now()", "(CAST(unixepoch('subsec') * 1000000 AS INTEGER))")
	q = regexp.MustCompile(`(?i)\s+FOR\s+UPDATE`).ReplaceAllString(q, "")
	return q
}
