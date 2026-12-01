//go:build js && wasm

package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"syscall/js"
	"time"
	"unicode/utf8"
)

type nodeSQLiteDriver struct{}

type nodeSQLiteConn struct {
	host js.Value
	id   int
}

type nodeSQLiteStmt struct {
	conn  *nodeSQLiteConn
	query string
}

type nodeSQLiteTx struct {
	conn *nodeSQLiteConn
	done bool
}

type nodeSQLiteRows struct {
	host    js.Value
	id      int
	queryID int
	columns []string
	closed  bool
}

type nodeSQLiteResult struct {
	changes      int64
	lastInsertID int64
}

type nodeSQLiteExecResponse struct {
	Error        string `json:"error"`
	Changes      int64  `json:"changes"`
	LastInsertID string `json:"lastInsertRowid"`
}

type nodeSQLiteQueryResponse struct {
	Error   string   `json:"error"`
	QueryID int      `json:"queryId"`
	Columns []string `json:"columns"`
}

type nodeSQLiteNextResponse struct {
	Error string            `json:"error"`
	Done  bool              `json:"done"`
	Row   []json.RawMessage `json:"row"`
}

type nodeSQLiteArgument struct {
	Type  string `json:"type,omitempty"`
	Value string `json:"value,omitempty"`
	Plain any    `json:"plain"`
}

func init() {
	sql.Register(driverName, nodeSQLiteDriver{})
}

func (nodeSQLiteDriver) Open(path string) (driver.Conn, error) {
	host := js.Global().Get("peltonSQLite")
	if host.Type() != js.TypeObject {
		return nil, errors.New("storage: Node SQLite host is unavailable")
	}
	value, err := callNode(host, "open", path)
	if err != nil {
		return nil, fmt.Errorf("storage: open Node SQLite database: %w", err)
	}
	if value.Type() != js.TypeNumber || value.Int() < 1 {
		return nil, errors.New("storage: Node SQLite host returned an invalid connection id")
	}
	return &nodeSQLiteConn{host: host, id: value.Int()}, nil
}

func (c *nodeSQLiteConn) Prepare(query string) (driver.Stmt, error) {
	return &nodeSQLiteStmt{conn: c, query: query}, nil
}

func (c *nodeSQLiteConn) Close() error {
	raw, err := c.callJSON("close", c.id)
	if err != nil {
		return fmt.Errorf("storage: close Node SQLite database: %w", err)
	}
	if err := decodeNodeSQLiteError(raw); err != nil {
		return fmt.Errorf("storage: close Node SQLite database: %w", err)
	}
	return nil
}

func (c *nodeSQLiteConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *nodeSQLiteConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.Isolation != driver.IsolationLevel(sql.LevelDefault) && opts.Isolation != driver.IsolationLevel(sql.LevelSerializable) {
		return nil, fmt.Errorf("storage: unsupported Node SQLite isolation level %d", opts.Isolation)
	}
	if opts.ReadOnly {
		return nil, errors.New("storage: read-only Node SQLite transactions are unsupported")
	}
	if _, err := c.execJSON("BEGIN IMMEDIATE", "[]"); err != nil {
		return nil, fmt.Errorf("storage: begin Node SQLite transaction: %w", err)
	}
	return &nodeSQLiteTx{conn: c}, nil
}

func (c *nodeSQLiteConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	argsJSON, err := encodeNodeSQLiteArgs(args)
	if err != nil {
		return nil, err
	}
	raw, err := c.callJSON("exec", c.id, query, argsJSON)
	if err != nil {
		return nil, fmt.Errorf("storage: execute Node SQLite statement: %w", err)
	}
	var response nodeSQLiteExecResponse
	if err := json.Unmarshal([]byte(raw), &response); err != nil {
		return nil, fmt.Errorf("storage: decode Node SQLite result: %w", err)
	}
	if response.Error != "" {
		return nil, errors.New(response.Error)
	}
	lastInsertID, err := strconv.ParseInt(response.LastInsertID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("storage: parse Node SQLite last insert id: %w", err)
	}
	return nodeSQLiteResult{changes: response.Changes, lastInsertID: lastInsertID}, nil
}

func (c *nodeSQLiteConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	argsJSON, err := encodeNodeSQLiteArgs(args)
	if err != nil {
		return nil, err
	}
	raw, err := c.callJSON("query", c.id, query, argsJSON)
	if err != nil {
		return nil, fmt.Errorf("storage: query Node SQLite database: %w", err)
	}
	var response nodeSQLiteQueryResponse
	if err := json.Unmarshal([]byte(raw), &response); err != nil {
		return nil, fmt.Errorf("storage: decode Node SQLite query: %w", err)
	}
	if response.Error != "" {
		return nil, errors.New(response.Error)
	}
	if response.QueryID < 1 {
		return nil, errors.New("storage: Node SQLite host returned an invalid query id")
	}
	return &nodeSQLiteRows{
		host:    c.host,
		id:      c.id,
		queryID: response.QueryID,
		columns: response.Columns,
	}, nil
}

func (c *nodeSQLiteConn) call(method string, args ...any) (js.Value, error) {
	return callNode(c.host, method, args...)
}

func (c *nodeSQLiteConn) callJSON(method string, args ...any) (string, error) {
	value, err := c.call(method, args...)
	if err != nil {
		return "", err
	}
	if value.Type() != js.TypeString {
		return "", fmt.Errorf("Node SQLite host %s returned %s, expected JSON text", method, value.Type())
	}
	return value.String(), nil
}

func (c *nodeSQLiteConn) execJSON(query, argsJSON string) (string, error) {
	raw, err := c.callJSON("exec", c.id, query, argsJSON)
	if err != nil {
		return "", err
	}
	var response struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &response); err != nil {
		return "", fmt.Errorf("decode Node SQLite result: %w", err)
	}
	if response.Error != "" {
		return "", errors.New(response.Error)
	}
	return raw, nil
}

func (s *nodeSQLiteStmt) Close() error {
	return nil
}

func (s *nodeSQLiteStmt) NumInput() int {
	return -1
}

func (s *nodeSQLiteStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.conn.ExecContext(context.Background(), s.query, namedValues(args))
}

func (s *nodeSQLiteStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.conn.QueryContext(context.Background(), s.query, namedValues(args))
}

func (tx *nodeSQLiteTx) Commit() error {
	if tx.done {
		return sql.ErrTxDone
	}
	_, err := tx.conn.execJSON("COMMIT", "[]")
	if err != nil {
		return fmt.Errorf("storage: commit Node SQLite transaction: %w", err)
	}
	tx.done = true
	return nil
}

func (tx *nodeSQLiteTx) Rollback() error {
	if tx.done {
		return sql.ErrTxDone
	}
	_, err := tx.conn.execJSON("ROLLBACK", "[]")
	if err != nil {
		return fmt.Errorf("storage: roll back Node SQLite transaction: %w", err)
	}
	tx.done = true
	return nil
}

func (r *nodeSQLiteRows) Columns() []string {
	return r.columns
}

func (r *nodeSQLiteRows) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	value, err := callNode(r.host, "closeQuery", r.id, r.queryID)
	if err != nil {
		return fmt.Errorf("storage: close Node SQLite query: %w", err)
	}
	if value.Type() != js.TypeString {
		return errors.New("storage: Node SQLite host returned an invalid close response")
	}
	if err := decodeNodeSQLiteError(value.String()); err != nil {
		return fmt.Errorf("storage: close Node SQLite query: %w", err)
	}
	return nil
}

func (r *nodeSQLiteRows) Next(dest []driver.Value) error {
	if r.closed {
		return io.EOF
	}
	value, err := callNode(r.host, "next", r.id, r.queryID)
	if err != nil {
		return fmt.Errorf("storage: read Node SQLite row: %w", err)
	}
	if value.Type() != js.TypeString {
		return errors.New("storage: Node SQLite host returned an invalid row")
	}
	var response nodeSQLiteNextResponse
	if err := json.Unmarshal([]byte(value.String()), &response); err != nil {
		return fmt.Errorf("storage: decode Node SQLite row: %w", err)
	}
	if response.Error != "" {
		return errors.New(response.Error)
	}
	if response.Done {
		return io.EOF
	}
	if len(response.Row) != len(dest) {
		return fmt.Errorf("storage: Node SQLite row has %d values, expected %d", len(response.Row), len(dest))
	}
	for i, cell := range response.Row {
		dest[i], err = decodeNodeSQLiteValue(cell)
		if err != nil {
			return fmt.Errorf("storage: decode Node SQLite column %d: %w", i, err)
		}
	}
	return nil
}

func (r nodeSQLiteResult) LastInsertId() (int64, error) {
	return r.lastInsertID, nil
}

func (r nodeSQLiteResult) RowsAffected() (int64, error) {
	return r.changes, nil
}

func namedValues(args []driver.Value) []driver.NamedValue {
	values := make([]driver.NamedValue, len(args))
	for i, value := range args {
		values[i] = driver.NamedValue{Ordinal: i + 1, Value: value}
	}
	return values
}

func encodeNodeSQLiteArgs(args []driver.NamedValue) (string, error) {
	values := make([]nodeSQLiteArgument, len(args))
	for i, arg := range args {
		switch value := arg.Value.(type) {
		case nil:
			values[i] = nodeSQLiteArgument{Type: "null"}
		case int64:
			values[i] = nodeSQLiteArgument{Type: "int64", Value: strconv.FormatInt(value, 10)}
		case float64:
			values[i] = nodeSQLiteArgument{Type: "float64", Value: strconv.FormatFloat(value, 'g', -1, 64)}
		case bool:
			values[i] = nodeSQLiteArgument{Type: "bool", Plain: value}
		case string:
			if utf8.ValidString(value) {
				values[i] = nodeSQLiteArgument{Type: "string", Plain: value}
			} else {
				values[i] = nodeSQLiteArgument{Type: "blob", Value: base64.StdEncoding.EncodeToString([]byte(value))}
			}
		case []byte:
			if value == nil {
				values[i] = nodeSQLiteArgument{Type: "null"}
			} else {
				values[i] = nodeSQLiteArgument{Type: "blob", Value: base64.StdEncoding.EncodeToString(value)}
			}
		case time.Time:
			values[i] = nodeSQLiteArgument{Type: "time", Plain: value.Format(time.RFC3339Nano)}
		default:
			return "", fmt.Errorf("storage: unsupported Node SQLite argument type %T", arg.Value)
		}
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return "", fmt.Errorf("storage: encode Node SQLite arguments: %w", err)
	}
	return string(encoded), nil
}

func decodeNodeSQLiteValue(raw json.RawMessage) (driver.Value, error) {
	if string(raw) == "null" {
		return nil, nil
	}
	var tagged struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(raw, &tagged); err == nil && tagged.Type != "" {
		switch tagged.Type {
		case "int64":
			value, err := strconv.ParseInt(tagged.Value, 10, 64)
			if err != nil {
				return nil, err
			}
			return value, nil
		case "blob":
			value, err := base64.StdEncoding.DecodeString(tagged.Value)
			if err != nil {
				return nil, err
			}
			return value, nil
		default:
			return nil, fmt.Errorf("unknown Node SQLite value type %q", tagged.Type)
		}
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	switch value := value.(type) {
	case bool:
		return value, nil
	case json.Number:
		if strings.ContainsAny(value.String(), ".eE") {
			f, err := value.Float64()
			return f, err
		}
		i, err := value.Int64()
		if err == nil {
			return i, nil
		}
		f, floatErr := value.Float64()
		if floatErr != nil {
			return nil, err
		}
		return f, nil
	case string:
		return value, nil
	default:
		return nil, fmt.Errorf("unexpected Node SQLite JSON value %T", value)
	}
}

func decodeNodeSQLiteError(raw string) error {
	var response struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &response); err != nil {
		return fmt.Errorf("decode Node SQLite response: %w", err)
	}
	if response.Error != "" {
		return errors.New(response.Error)
	}
	return nil
}

func callNode(host js.Value, method string, args ...any) (value js.Value, err error) {
	fn := host.Get(method)
	if fn.Type() != js.TypeFunction {
		return js.Undefined(), fmt.Errorf("Node SQLite host method %q is unavailable", method)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("Node SQLite host method %q: %v", method, recovered)
		}
	}()
	value = fn.Invoke(args...)
	return value, nil
}

var (
	_ driver.Driver         = nodeSQLiteDriver{}
	_ driver.Conn           = (*nodeSQLiteConn)(nil)
	_ driver.ConnBeginTx    = (*nodeSQLiteConn)(nil)
	_ driver.ExecerContext  = (*nodeSQLiteConn)(nil)
	_ driver.QueryerContext = (*nodeSQLiteConn)(nil)
	_ driver.Stmt           = (*nodeSQLiteStmt)(nil)
	_ driver.Tx             = (*nodeSQLiteTx)(nil)
	_ driver.Rows           = (*nodeSQLiteRows)(nil)
	_ driver.Result         = nodeSQLiteResult{}
)
