package desktop

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/peltonapp/Pelton/internal/webbridge"
)

func TestWebMethodIDsMatchGeneratedBindings(t *testing.T) {
	if got, want := webMethodID("AIProviderKinds"), uint32(1056614892); got != want {
		t.Fatalf("AIProviderKinds id = %d, want %d", got, want)
	}
	invoker, err := newWebInvoker(&App{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(invoker.methods), 629; got != want {
		t.Fatalf("registered browser bindings = %d, want %d", got, want)
	}
}

func TestWebInvokerCallsByIDAndName(t *testing.T) {
	app := &App{version: "web-test"}
	invoker, err := newWebInvoker(app)
	if err != nil {
		t.Fatal(err)
	}
	id := webMethodID("AppVersion")
	for _, call := range []webbridge.Call{
		{MethodID: &id},
		{MethodName: webAppFQN + "AppVersion"},
	} {
		result, err := invoker.Invoke(context.Background(), call)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := result.(string); !ok || got != "web-test" {
			t.Fatalf("AppVersion result = %#v", result)
		}
	}
}

func TestWebInvokerRejectsUnboundMethods(t *testing.T) {
	invoker, err := newWebInvoker(&App{})
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []webbridge.Call{
		{MethodName: webAppFQN + "ServiceStartup"},
		{MethodName: "other.App.AppVersion"},
		{MethodID: new(uint32)},
	} {
		if _, err := invoker.Invoke(context.Background(), call); err == nil {
			t.Fatalf("Invoke(%#v) succeeded", call)
		}
	}
}

func TestBindingArgsInjectsContextAndDecodesArguments(t *testing.T) {
	methodType := reflect.TypeOf(func(context.Context, int, string) {})
	ctx := context.WithValue(context.Background(), struct{}{}, "request")
	args, err := bindingArgs(methodType, []json.RawMessage{json.RawMessage(`7`), json.RawMessage(`"mail"`)}, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 3 || args[0].Interface().(context.Context).Value(struct{}{}) != "request" {
		t.Fatalf("context args = %#v", args)
	}
	if args[1].Int() != 7 || args[2].String() != "mail" {
		t.Fatalf("decoded args = %#v", args)
	}
}

func TestBindingArgsRejectsMissingAndInvalidValues(t *testing.T) {
	methodType := reflect.TypeOf(func(int) {})
	for _, raw := range [][]json.RawMessage{
		nil,
		{json.RawMessage(`"not a number"`)},
	} {
		if _, err := bindingArgs(methodType, raw, context.Background()); err == nil {
			t.Fatalf("bindingArgs(%q) succeeded", raw)
		}
	}
}
