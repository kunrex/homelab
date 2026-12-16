package main

import "testing"

func TestRunValidatesCommandBeforeConfiguration(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{nil, {}, {"unknown"}, {"setup", "run"}, {"run", "extra"}, {""}} {
		if err := run(args); err == nil || err.Error() != "usage: agents <setup|run>" {
			t.Fatalf("run(%q) = %v, want usage error before loading config or opening a database", args, err)
		}
	}
}
