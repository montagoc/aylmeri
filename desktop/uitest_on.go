//go:build uitest

package main

import (
	"bufio"
	"fmt"
	"os"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// This file exists only in builds made with -tags uitest. It lets the
// test driver run steps inside the real window by writing lines of
// JavaScript to standard input, and keeps tokens out of the real
// keyring. The installed application is never built with this tag.

func newSecrets() *keyringSecrets {
	return &keyringSecrets{test: true, memory: map[string]string{}}
}

var uitestOnce sync.Once

func startUITest(b *Bridge) {
	uitestOnce.Do(func() {
		fmt.Println("UITEST ready")
		go func() {
			in := bufio.NewReaderSize(os.Stdin, 1<<20)
			for {
				line, err := in.ReadString('\n')
				if line != "" {
					runtime.WindowExecJS(b.ctx, line)
				}
				if err != nil {
					return
				}
			}
		}()
	})
}

// Report prints a line from the interface to standard output.
func (b *Bridge) Report(line string) {
	fmt.Println("UITEST " + line)
}
