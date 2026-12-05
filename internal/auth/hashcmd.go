package auth

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// maxPasswordInput bounds how much of stdin is read; a bcrypt password is at
// most 72 bytes, so anything near this size is a mistake.
const maxPasswordInput = 1024

// WriteHash reads one line from in as the password and writes its bcrypt hash
// and a newline to out. It backs the hash-password command, so the line may
// lack a trailing newline (as with echo -n).
func WriteHash(input io.Reader, out io.Writer) error {
	line, err := bufio.NewReader(io.LimitReader(input, maxPasswordInput)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read password: %w", err)
	}
	password := strings.TrimRight(line, "\r\n")
	if password == "" {
		return errors.New("password is empty")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, hash); err != nil {
		return fmt.Errorf("write hash: %w", err)
	}
	return nil
}
