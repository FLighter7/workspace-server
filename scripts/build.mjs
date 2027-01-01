// Builds the release: the web page, then the server for every platform, into
// a clean dist/ with SHA256SUMS. The release workflow runs this same script.
//
//   node scripts/build.mjs x.x.x   a normal build of that version
//   node scripts/build.mjs dev     a development build
//
// The version goes into `workspace-server version`, and the program behaves by
// it (D11 in docs/architecture.md), so there is no default. The release passes
// its tag: a leading "v" and a suffix such as "-rc.1" are fine.

import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

/** Every platform a release carries: GOOS, GOARCH, and the system's name in the file's. */
const TARGETS = [
	['darwin', 'arm64', 'mac'],
	['darwin', 'amd64', 'mac'],
	['windows', 'amd64', 'windows'],
	['linux', 'amd64', 'linux'],
	['linux', 'arm64', 'linux'],
];

const ROOT = resolve(import.meta.dirname, '..');
const DIST = join(ROOT, 'dist');
const VERSION = /^(dev|v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?)$/;

const USAGE = `usage: node scripts/build.mjs <version>

  x.x.x   a normal build of that version, such as 1.2.3 or 1.2.3-rc.1
  dev     a development build: it cannot start at login, and opens only the
          server folders that a development build made`;

const [version, ...extra] = process.argv.slice(2);
if (version === undefined || extra.length > 0 || !VERSION.test(version)) {
	const wrong =
		version === undefined
			? 'name the version to build'
			: extra.length > 0
				? `one version only, not "${[version, ...extra].join(' ')}"`
				: `"${version}" is not a version`;
	console.error(`${wrong}; nothing was built\n\n${USAGE}`);
	process.exit(2);
}

function run(command, args, env = {}) {
	console.log(`> ${command} ${args.join(' ')}`);
	// pnpm is a .cmd file on Windows, which only cmd.exe starts.
	const [file, argv] =
		process.platform === 'win32' && command === 'pnpm'
			? ['cmd.exe', ['/d', '/s', '/c', command, ...args]]
			: [command, args];
	const result = spawnSync(file, argv, {
		cwd: ROOT,
		stdio: 'inherit',
		env: { ...process.env, ...env },
	});
	if (result.status !== 0) {
		console.error(`${command} failed${result.error ? `: ${result.error.message}` : ''}`);
		process.exit(1);
	}
}

// The page, which every binary embeds.
run('pnpm', ['--dir', 'client-wss', 'install', '--frozen-lockfile']);
run('pnpm', ['--dir', 'client-wss', 'run', 'build']);
if (!existsSync(join(ROOT, 'internal', 'web', 'ui', 'dist', 'index.html'))) {
	console.error('the page was not built: internal/web/ui/dist/index.html is missing');
	process.exit(1);
}

rmSync(DIST, { recursive: true, force: true });
mkdirSync(DIST);

const files = [];
for (const [goos, goarch, system] of TARGETS) {
	const name = `wss-${system}-${goarch}${goos === 'windows' ? '.exe' : ''}`;
	run(
		'go',
		[
			'build',
			'-trimpath',
			'-ldflags',
			`-s -w -X main.version=${version}`,
			'-o',
			join(DIST, name),
			'./cmd/workspace-server',
		],
		{ CGO_ENABLED: '0', GOOS: goos, GOARCH: goarch },
	);
	files.push(name);
}

// The format of sha256sum, so that `sha256sum -c SHA256SUMS` checks it.
const sums = files
	.map((name) => {
		const hash = createHash('sha256')
			.update(readFileSync(join(DIST, name)))
			.digest('hex');
		return `${hash}  ${name}\n`;
	})
	.join('');
writeFileSync(join(DIST, 'SHA256SUMS'), sums);

console.log(`\n${version}, in dist/:\n${sums}`);
