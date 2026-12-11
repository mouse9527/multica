# Fork-only file (not present upstream). Used by docker/runtime/smoke.sh; it is
# piped into the image under test, never copied into it.
"""Fail if anything under the given roots looks like a real credential.

  python3 scan_secrets.py <root> [<root>...]

Patterns need the full shape of a live credential (prefix plus body length and
charset), so library code that only mentions a prefix (a CLI validating
"sk-ant-", say) does not match. Findings print the path, pattern name and byte
offset, never the matched text.
"""
import os
import re
import stat
import sys

PATTERNS = {
    'github-token': rb'(?<![A-Za-z0-9_])gh[pousr]_[A-Za-z0-9]{36}(?![A-Za-z0-9_])',
    'github-pat': rb'github_pat_[A-Za-z0-9]{22}_[A-Za-z0-9]{59}',
    'anthropic-key': rb'sk-ant-(?:api|admin|oat)[0-9]{2}-[A-Za-z0-9_-]{80,}',
    'openai-key': rb'sk-[A-Za-z0-9_-]{16,}T3BlbkFJ[A-Za-z0-9_-]{16,}',
    'aws-access-key': rb'(?<![A-Z0-9])AKIA[0-9A-Z]{16}(?![A-Z0-9])',
    'google-api-key': rb'(?<![A-Za-z0-9_-])AIza[0-9A-Za-z_-]{35}(?![A-Za-z0-9_-])',
    'slack-token': rb'xox[abprs]-[0-9]{8,}-[0-9A-Za-z-]{20,}',
    'multica-token': rb'(?<![A-Za-z0-9_])m(?:ul|dt|at)_[0-9a-f]{40}(?![A-Za-z0-9_])',
    'private-key': rb'-----BEGIN (?:RSA |EC |DSA |OPENSSH |ENCRYPTED )?PRIVATE KEY-----\r?\n[A-Za-z0-9+/=\r\n]{200,}',
}
# Documented placeholder values that match the shapes above.
ALLOWED = {b'AKIAIOSFODNN7EXAMPLE', b'AKIAI44QH8DHBEXAMPLE'}
# (pattern, path regex) for strings that ship publicly inside a pinned
# package and are not credentials of this deployment: dsh's inspector bundles
# the Chrome DevTools frontend, which embeds Chromium's public API key.
ALLOWED_PATHS = [
    ('google-api-key', re.compile(
        r'^/opt/multica-runtime/cli/node_modules/@deepseek-ai/dsh-experimental-inspector/lib/devtools/')),
]
MAX_BYTES = 512 * 1024 * 1024
COMPILED = {k: re.compile(v) for k, v in PATTERNS.items()}


def scan_file(path):
    try:
        st = os.lstat(path)
        if not stat.S_ISREG(st.st_mode) or st.st_size == 0 or st.st_size > MAX_BYTES:
            return []
        with open(path, 'rb') as f:
            data = f.read()
    except OSError:
        return []
    allowed_here = {name for name, rx_path in ALLOWED_PATHS if rx_path.match(path)}
    return [(path, name, m.start())
            for name, rx in COMPILED.items() if name not in allowed_here
            for m in rx.finditer(data) if m.group(0) not in ALLOWED]


def main(roots):
    findings, files = [], 0
    for root in roots:
        for d, _, names in os.walk(root):
            for n in names:
                files += 1
                findings += scan_file(os.path.join(d, n))
    for path, name, offset in findings:
        print('FOUND %s in %s at byte %d' % (name, path, offset))
    print('scanned %d files under %s: %d finding(s)' % (files, ' '.join(roots), len(findings)))
    return 1 if findings else 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:] or ['.']))
