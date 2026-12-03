#!/usr/bin/env python3
"""Offline contract checks: never calls Docker or starts application services."""
import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest


class BuildContract(unittest.TestCase):
    def test_build_only_and_credentials_are_preserved(self):
        source = pathlib.Path(__file__).resolve().with_name('littly-build.sh')
        with tempfile.TemporaryDirectory(prefix='littly-build-contract-') as directory:
            root = pathlib.Path(directory)
            (root / 'scripts').mkdir()
            shutil.copy2(source, root / 'scripts/littly-build.sh')
            (root / 'source.txt').write_text('fixture')
            (root / '.env').write_text('LITTLY_ADMIN_TOKEN=existing-admin\n')
            tools = root / 'bin'
            tools.mkdir()
            commands = {
                'git': '''#!/bin/sh
case "$1" in
 rev-parse) printf '0123456789012345678901234567890123456789\n';;
 ls-files) printf 'source.txt\\0';;
 show) printf '2026-11-14T00:00:00Z\n';;
 *) exit 99;;
esac
''',
                'docker': '''#!/bin/sh
[ "$1" = build ] || exit 98
printf '%s\n' "$*" >> "$BUILD_LOG"
while [ "$#" -gt 0 ]; do
 if [ "$1" = --iidfile ]; then shift; printf 'sha256:fixture\n' > "$1"; fi
 shift
done
''',
            }
            for name, body in commands.items():
                executable = tools / name
                executable.write_text(body)
                executable.chmod(0o755)
            env = dict(os.environ, PATH=f'{tools}:{os.environ["PATH"]}',
                       BUILD_LOG=str(root / 'commands'), LITTLY_BUILD_DIR=str(root / 'artifacts'))
            for key in ('LITTLY_RELEASE', 'LITTLY_IMAGE_PREFIX'):
                env.pop(key, None)
            for _ in range(2):
                subprocess.run(['bash', str(root / 'scripts/littly-build.sh')],
                               env=env, check=True, text=True)
            credentials = (root / '.env').read_text().splitlines()
            self.assertEqual(credentials[0], 'LITTLY_ADMIN_TOKEN=existing-admin')
            self.assertEqual(len(credentials), 4)
            self.assertEqual((root / '.env').stat().st_mode & 0o777, 0o600)
            commands = (root / 'commands').read_text().splitlines()
            self.assertEqual(len(commands), 10)
            self.assertTrue(all(line.startswith('build ') for line in commands))
            self.assertFalse(any(':latest' in line or 'compose' in line for line in commands))
            self.assertEqual(len(list((root / 'artifacts').glob('*.iid'))), 5)
            self.assertIn('LITTLY_RELEASE=012345678901-', (root / 'artifacts/release.env').read_text())


if __name__ == '__main__':
    unittest.main()
