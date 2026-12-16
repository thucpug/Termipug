// Runs the Go tests, which are kept here instead of next to the code:
//
//	go run -C test .                     all of them
//	go run -C test . -v -run TestShare   any flag of go test
//	go run -C test . ./internal/vault    one package
//
// app holds the tests of the root package, every other folder those of
// internal/<folder>. Go wants a test in the folder of its package, so this
// passes go test an overlay that shows the files there. A failure in
// internal/vault/x_test.go is therefore about test/vault/x_test.go.
//
// This folder is a module of its own, so that ./... in the app skips it.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	code, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "test:", err)
		code = 1
	}
	os.Exit(code)
}

func run(args []string) (int, error) {
	here, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	root := filepath.Dir(here)
	files, err := filepath.Glob(filepath.Join(here, "*", "*_test.go"))
	if err != nil {
		return 0, err
	}
	if len(files) == 0 {
		return 0, errors.New("no tests found, run this in the test folder: go run -C test .")
	}

	replace := map[string]string{}
	for _, f := range files {
		folder := filepath.Base(filepath.Dir(f))
		pkg := filepath.Join(root, "internal", folder)
		if folder == "app" {
			pkg = root
		}
		if _, err := os.Stat(pkg); err != nil {
			return 0, fmt.Errorf("test/%s has no package to test: %w", folder, err)
		}
		replace[filepath.Join(pkg, filepath.Base(f))] = f
	}
	blob, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return 0, err
	}
	tmp, err := os.MkdirTemp("", "termipug-test")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	overlay := filepath.Join(tmp, "overlay.json")
	if err := os.WriteFile(overlay, blob, 0o600); err != nil {
		return 0, err
	}

	cmdArgs := append([]string{"test", "-overlay", overlay}, args...)
	if !namesPackage(args) {
		cmdArgs = append(cmdArgs, "./...")
	}
	cmd := exec.Command("go", cmdArgs...)
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

func namesPackage(args []string) bool {
	for _, a := range args {
		if a == "." || strings.HasPrefix(a, "./") || strings.HasPrefix(a, `.\`) {
			return true
		}
	}
	return false
}
