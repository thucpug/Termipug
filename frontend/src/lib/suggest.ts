// Command suggestions, in the manner of PSReadLine: the newest matching command
// from this computer's history, then a few everyday ones.

export interface HistoryEntry {
  cmd: string;
  host: string;
}

const COMMON = [
  'ls -la', 'cd /var/www', 'cd /etc/nginx', 'cat /etc/os-release', 'df -h', 'du -sh *', 'free -h', 'top', 'htop', 'uptime', 'ps aux | grep ',
  'tail -f /var/log/syslog', 'tail -f /var/log/nginx/error.log', 'journalctl -xe', 'journalctl -f -u ',
  'systemctl status ', 'systemctl restart ', 'systemctl restart nginx', 'systemctl list-units --type=service --state=running',
  'nginx -t', 'docker ps', 'docker ps -a', 'docker compose up -d', 'docker compose logs -f', 'docker logs -f ', 'docker exec -it ',
  'apt update && apt upgrade -y', 'apt install ', 'dnf update -y', 'ss -tulpn', 'ip a', 'ufw status', 'git status', 'git pull', 'git log --oneline',
  'chmod +x ', 'chown -R www-data:www-data ', 'find . -name ', 'grep -rn ', 'tar -czvf ', 'tar -xzvf ', 'nano ', 'vim ', 'tmux ls', 'tmux attach', 'crontab -e', 'history',
];

/** Commands that continue line, best first: this host, other hosts, common ones. */
export function suggest(line: string, host: string, history: readonly HistoryEntry[], max: number): string[] {
  if (!line.trim()) return [];
  const out: string[] = [];
  const take = (cmd: string) => {
    if (out.length < max && cmd.length > line.length && cmd.startsWith(line) && !out.includes(cmd)) out.push(cmd);
  };
  for (let i = history.length - 1; i >= 0; i--) if (history[i].host === host) take(history[i].cmd);
  for (let i = history.length - 1; i >= 0; i--) if (history[i].host !== host) take(history[i].cmd);
  for (const c of COMMON) take(c);
  return out;
}

/** The next word of rest, with the blanks before it. */
export function nextWord(rest: string): string {
  return /^\s*\S+/.exec(rest)?.[0] ?? rest;
}
