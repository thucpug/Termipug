// Paths of Windows as WSL sees them.

/** C:\\a b\\c as /mnt/c/a b/c; files of a Linux itself keep their own path. */
export function toWslPath(p: string): string {
  const own = /^\\\\wsl(?:\.localhost|\$)\\[^\\]+(.*)$/i.exec(p);
  if (own) return own[1].replaceAll('\\', '/') || '/';
  const drive = /^([a-z]):(.*)$/i.exec(p);
  const rest = (drive ? drive[2] : p).replaceAll('\\', '/');
  return drive ? `/mnt/${drive[1].toLowerCase()}${rest}` : rest;
}

/** Quotes a word for the shell when it needs it. */
export function shellQuote(s: string): string {
  return /^[\w@%+=:,./-]+$/.test(s) ? s : `'${s.replaceAll("'", "'\\''")}'`;
}
