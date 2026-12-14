// Command hash-password reads a password from stdin and prints its bcrypt
// hash, for APP_PASSWORD_HASH:
//
//	read -rs PW && printf %s "$PW" | go run ./cmd/hash-password; unset PW
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dianabarsan/vibe-training/internal/auth"
)

func main() {
	if err := writeHash(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// maxPasswordInput bounds how much of stdin is read; a bcrypt password is at
// most 72 bytes, so anything near this size is a mistake.
const maxPasswordInput = 1024

// writeHash reads one line from input as the password and writes its bcrypt
// hash and a newline to out. The line may lack a trailing newline (as with
// printf or echo -n).
func writeHash(input io.Reader, out io.Writer) error {
	line, err := bufio.NewReader(io.LimitReader(input, maxPasswordInput)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read password: %w", err)
	}
	password := strings.TrimRight(line, "\r\n")
	if password == "" {
		return errors.New("password is empty")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, hash); err != nil {
		return fmt.Errorf("write hash: %w", err)
	}
	return nil
}
