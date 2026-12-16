package main

import (
	"reflect"
	"testing"
)

// Los runners de GitHub Actions instalados, según systemd.
func TestListRunners(t *testing.T) {
	sinCmd(t)
	if listRunners() != nil {
		t.Error("sin systemctl")
	}
	fakeCmd(t, "systemctl", `printf 'actions.runner.x-y.uburoom.service loaded active running GitHub runner\nactions.runner.x-z.uburoom.service loaded inactive dead\nactions.runner.raro\nactions.runner.corta loaded active\nssh.service loaded active running\n\n'`)
	want := []RunnerInfo{{Service: "actions.runner.x-y.uburoom.service", Active: true}, {Service: "actions.runner.x-z.uburoom.service"}, {Service: "actions.runner.raro"}, {Service: "actions.runner.corta"}}
	if got := listRunners(); !reflect.DeepEqual(got, want) {
		t.Errorf("runners: %+v", got)
	}
}
