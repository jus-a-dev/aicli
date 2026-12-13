# Security Policy

## Supported Versions

| Version | Supported |
|---------|-----------|
| 0.1.x   | ✅        |

## Reporting a Vulnerability

**Do not open a public GitHub issue for security vulnerabilities.**

Please report security vulnerabilities by emailing the maintainer directly or opening a [GitHub Security Advisory](https://github.com/jus-a-dev/aicli/security/advisories/new).

Include:
- Description of the vulnerability
- Steps to reproduce
- Potential impact
- Suggested fix (if any)

You will receive a response within 48 hours. We aim to release a fix within 7 days of confirmation.

## Security Considerations

aicli runs shell commands and reads/writes files on your behalf. Please review:

- **API keys** are never written to config files committed to git. Use env vars or system keychain.
- **Shell execution** (`run_command` tool) is available through agent mode; review commands carefully before approving them.
- **File edits** are checkpointed before applying — use `/undo` to revert any unwanted change.
- **Secret scanning** is enabled by default — aicli warns before sending files with detected credentials to an LLM.
