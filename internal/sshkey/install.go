package sshkey

import (
	"strings"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
)

// installScript reads one public key line from stdin and adds it to
// authorized_keys. It is POSIX sh, one line and free of single quotes, so any
// login shell (bash, dash, fish, csh) hands it to sh unchanged.
//
// The key counts as installed when its type and data are on a line that is not
// a comment; the key comment does not matter.
func installScript() string {
	return strings.Join([]string{
		`umask 077`,
		`IFS= read -r line`,
		`key=$(printf "%s\n" "$line" | cut -d " " -f 1,2)`,
		`if [ -z "$key" ]; then echo "` + i18n.T("Public key không hợp lệ.") + `" >&2; exit 1; fi`,
		`cd || exit 1`,
		`mkdir -p .ssh && chmod 700 .ssh || exit 1`,
		`f=.ssh/authorized_keys`,
		`touch "$f" && chmod 600 "$f" || exit 1`,
		`if grep -v "^[[:space:]]*#" "$f" | grep -qF -e "$key"; then exit 0; fi`,
		// Do not glue the key to a last line that lacks its newline.
		`if [ -n "$(tail -c 1 "$f")" ]; then echo >> "$f" || exit 1; fi`,
		`printf "%s\n" "$line" >> "$f" || exit 1`,
		// SELinux: sshd may not read a file with the wrong label.
		`if command -v restorecon >/dev/null 2>&1; then restorecon -RF .ssh >/dev/null 2>&1; fi`,
		`exit 0`,
	}, "; ")
}

// InstallCommand returns a command that adds publicLine to the authorized_keys
// of the login user, and the input to give it. The key only travels through
// stdin, so nothing in its comment can reach a shell. Running it again changes
// nothing. With an invalid publicLine the command fails without side effects.
func InstallCommand(publicLine string) (cmd string, stdin []byte) {
	cmd = "sh -c '" + installScript() + "'"
	first, _, _ := strings.Cut(strings.TrimSpace(publicLine), "\n")
	key, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(first))
	if err != nil {
		return cmd, []byte("\n")
	}
	return cmd, []byte(authorizedLine(key, clean(comment)) + "\n")
}
