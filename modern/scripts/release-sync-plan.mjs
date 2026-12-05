import { spawnSync } from 'node:child_process';

const run = (args, { allowFailure = false } = {}) => {
  const result = spawnSync('git', args, { encoding: 'utf8' });
  if (result.error) throw result.error;
  if (!allowFailure && result.status !== 0) {
    throw new Error(`git ${args.join(' ')} failed: ${(result.stderr || result.stdout).trim()}`);
  }
  return (result.stdout || '').trim();
};

const remote = 'fork';
const branch = 'master';
const remoteURL = run(['remote', 'get-url', remote]);
if (remoteURL !== 'ssh://git@github.com/kokizzu/hakuneko.git') {
  throw new Error(`Unexpected ${remote} URL: ${remoteURL}`);
}
const advertisedHead = run(['ls-remote', '--symref', remote, 'HEAD']);
if (!advertisedHead.split('\n').some((line) => line === `ref: refs/heads/${branch}\tHEAD`)) {
  throw new Error(`${remote} default branch is not ${branch}`);
}

run(['fetch', '--no-tags', remote, branch]);
const remoteRef = `refs/remotes/${remote}/${branch}`;
const base = run(['merge-base', 'HEAD', remoteRef], { allowFailure: true });
process.stdout.write(`Verified ${remoteURL}; default branch ${branch}\n`);
if (!base) {
  const remoteHead = run(['log', '-1', '--format=%H %s', remoteRef]);
  const localHead = run(['log', '-1', '--format=%H %s', 'HEAD']);
  const remotePaths = run(['diff-tree', '--no-commit-id', '--name-status', '-r', remoteRef]);
  process.stdout.write('Local and remote histories have no common ancestor; do not merge or force-push automatically.\n');
  process.stdout.write(`Local HEAD: ${localHead}\nRemote HEAD: ${remoteHead}\n`);
  process.stdout.write(`Remote HEAD changed paths:\n${remotePaths || '(none)'}\n`);
  process.stdout.write('Safe automatic integration: no\n');
  process.exit(0);
}

const counts = run(['rev-list', '--left-right', '--count', `${remoteRef}...HEAD`]);
const [remoteOnly, localOnly] = counts.split(/\s+/).map(Number);
const remoteCommits = run(['log', '--oneline', '--decorate', `${base}..${remoteRef}`], { allowFailure: true });
const remotePaths = run(['diff', '--name-only', base, remoteRef]).split('\n').filter(Boolean);
const dirty = [
  run(['diff', '--name-only']),
  run(['diff', '--cached', '--name-only']),
  run(['ls-files', '--others', '--exclude-standard']),
].join('\n').split('\n').filter(Boolean);
const dirtyPaths = new Set(dirty);
const overlaps = remotePaths.filter((path) => dirtyPaths.has(path));

process.stdout.write(`Remote-only commits: ${remoteOnly}; local-only commits: ${localOnly}\n`);
process.stdout.write(`Remote commits since common base:\n${remoteCommits || '(none)'}\n`);
process.stdout.write(`Remote changed paths: ${remotePaths.length}\n`);
process.stdout.write(`Dirty paths overlapping remote updates: ${overlaps.length}\n`);
for (const path of overlaps) process.stdout.write(`  ${path}\n`);
process.stdout.write(`Safe to consider fast-forward integration: ${overlaps.length === 0 ? 'yes' : 'no'}\n`);
