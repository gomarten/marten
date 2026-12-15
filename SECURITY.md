# Security Policy

## Supported Versions

| Version | Supported          |
| ------- | ------------------ |
| 1.0.x   | Yes, upon release |
| 0.1.x   | Yes until 1.0.0 is published |

## Reporting a Vulnerability

If you discover a security vulnerability in Marten, please report it responsibly:

1. **Do not** open a public GitHub issue
2. Use **Report a vulnerability** in the [GitHub Security Advisories page](https://github.com/gomarten/marten/security/advisories) when private reporting is enabled
3. Include a detailed description of the vulnerability
4. Provide steps to reproduce if possible

We will respond within 48 hours and work with you to understand and address the issue.

## Security Best Practices

When using Marten:

- Always use HTTPS in production
- Use the `Secure` middleware for security headers
- Use the `RateLimit` middleware to prevent abuse
- Validate and sanitize all user input
- Use `BodyLimit` middleware to prevent large payload attacks
- Use `SetTrustedProxies` before basing rate limits or access decisions on client IPs
- Serve static files from a directory you control and run a supported Go release in production
