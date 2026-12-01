package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"reflect"
	"strings"

	"github.com/peltonapp/Pelton/internal/webbridge"
)

const webAppFQN = "github.com/peltonapp/Pelton/internal/desktop.App."

var (
	bindingContextType = reflect.TypeOf((*context.Context)(nil)).Elem()
	bindingErrorType   = reflect.TypeOf((*error)(nil)).Elem()
)

type webMethod struct {
	name  string
	value reflect.Value
}

type webInvoker struct {
	methods map[uint32]webMethod
}

func newWebInvoker(app *App) (*webInvoker, error) {
	methods := make(map[uint32]webMethod)
	value := reflect.ValueOf(app)
	typeOfApp := value.Type()
	for i := 0; i < typeOfApp.NumMethod(); i++ {
		method := typeOfApp.Method(i)
		if method.Name == "ServiceStartup" {
			continue
		}
		id := webMethodID(method.Name)
		if _, exists := methods[id]; exists {
			return nil, fmt.Errorf("desktop: duplicate browser binding id for %s", method.Name)
		}
		methods[id] = webMethod{name: method.Name, value: value.Method(i)}
	}
	return &webInvoker{methods: methods}, nil
}

func (i *webInvoker) Invoke(ctx context.Context, call webbridge.Call) (any, error) {
	var method webMethod
	switch {
	case call.MethodID != nil:
		var ok bool
		method, ok = i.methods[*call.MethodID]
		if !ok {
			return nil, &webInvocationError{kind: "ReferenceError", message: "unknown binding method"}
		}
	case call.MethodName != "":
		name, ok := strings.CutPrefix(call.MethodName, webAppFQN)
		if !ok || strings.Contains(name, ".") {
			return nil, &webInvocationError{kind: "ReferenceError", message: "unknown binding method"}
		}
		var exists bool
		method, exists = i.methods[webMethodID(name)]
		if !exists || method.name != name {
			return nil, &webInvocationError{kind: "ReferenceError", message: "unknown binding method"}
		}
	default:
		return nil, &webInvocationError{kind: "TypeError", message: "binding method is missing"}
	}

	args, err := bindingArgs(method.value.Type(), call.Args, ctx)
	if err != nil {
		return nil, &webInvocationError{kind: "TypeError", message: err.Error()}
	}
	results := method.value.Call(args)
	outputCount := len(results)
	if outputCount > 0 && results[outputCount-1].Type().Implements(bindingErrorType) {
		resultErr := results[outputCount-1]
		outputCount--
		if !isNilValue(resultErr) {
			return nil, &webInvocationError{kind: "RuntimeError", message: resultErr.Interface().(error).Error()}
		}
	}
	switch outputCount {
	case 0:
		return nil, nil
	case 1:
		return results[0].Interface(), nil
	default:
		values := make([]any, outputCount)
		for i := range outputCount {
			values[i] = results[i].Interface()
		}
		return values, nil
	}
}

func bindingArgs(methodType reflect.Type, raw []json.RawMessage, ctx context.Context) ([]reflect.Value, error) {
	hasContext := methodType.NumIn() > 0 && isContextType(methodType.In(0))
	inputCount := methodType.NumIn()
	argIndex := 0
	values := make([]reflect.Value, 0, inputCount+len(raw))
	paramIndex := 0
	if hasContext {
		values = append(values, reflect.ValueOf(ctx))
		paramIndex++
	}

	fixedCount := inputCount
	if methodType.IsVariadic() {
		fixedCount--
	}
	requiredArgs := fixedCount - paramIndex
	if len(raw) < requiredArgs {
		return nil, fmt.Errorf("expected at least %d arguments, got %d", requiredArgs, len(raw))
	}
	for ; paramIndex < fixedCount; paramIndex++ {
		if argIndex >= len(raw) {
			return nil, fmt.Errorf("expected %d arguments, got %d", requiredArgs, len(raw))
		}
		value, err := decodeBindingArg(raw[argIndex], methodType.In(paramIndex))
		if err != nil {
			return nil, fmt.Errorf("argument %d: %w", argIndex, err)
		}
		values = append(values, value)
		argIndex++
	}
	if methodType.IsVariadic() {
		elemType := methodType.In(inputCount - 1).Elem()
		for ; argIndex < len(raw); argIndex++ {
			value, err := decodeBindingArg(raw[argIndex], elemType)
			if err != nil {
				return nil, fmt.Errorf("argument %d: %w", argIndex, err)
			}
			values = append(values, value)
		}
	} else if argIndex < len(raw) {
		return nil, fmt.Errorf("expected %d arguments, got %d", requiredArgs, len(raw))
	}
	return values, nil
}

func decodeBindingArg(raw json.RawMessage, target reflect.Type) (reflect.Value, error) {
	value := reflect.New(target)
	if err := json.Unmarshal(raw, value.Interface()); err != nil {
		return reflect.Value{}, err
	}
	return value.Elem(), nil
}

func isContextType(t reflect.Type) bool {
	return t == bindingContextType || t.Implements(bindingContextType)
}

func isNilValue(value reflect.Value) bool {
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func webMethodID(name string) uint32 {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(webAppFQN + name))
	return hash.Sum32()
}

type webInvocationError struct {
	kind    string
	message string
}

func (e *webInvocationError) Error() string {
	return e.message
}

// Kind returns the JavaScript error type for the browser binding transport.
func (e *webInvocationError) Kind() string {
	return e.kind
}
