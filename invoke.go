//go:build devbridge || android || ios

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// invoke calls a method of the app by its name, for the interfaces that are not the window of Wails.
func invoke(a *App, name string, body []byte) ([]byte, error) {
	m := reflect.ValueOf(a).MethodByName(name)
	if !m.IsValid() {
		return nil, errors.New("no method " + name)
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || len(raw) != m.Type().NumIn() {
		return nil, fmt.Errorf("%s wants %d arguments, got %d (%v)", name, m.Type().NumIn(), len(raw), err)
	}
	args := make([]reflect.Value, len(raw))
	for i := range raw {
		v := reflect.New(m.Type().In(i))
		if err := json.Unmarshal(raw[i], v.Interface()); err != nil {
			return nil, fmt.Errorf("%s argument %d: %v", name, i, err)
		}
		args[i] = v.Elem()
	}
	out := m.Call(args)
	if n := len(out); n > 0 && m.Type().Out(n-1).Name() == "error" {
		if err, _ := out[n-1].Interface().(error); err != nil {
			return nil, err
		}
		out = out[:n-1]
	}
	if len(out) == 0 {
		return []byte("null"), nil
	}
	return json.Marshal(out[0].Interface())
}
