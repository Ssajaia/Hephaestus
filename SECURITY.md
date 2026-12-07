# Security Policy

## Supported versions

Only the latest release receives security fixes.

## Reporting a vulnerability

Please do not open a public issue for security problems.

Report it privately through GitHub: go to the repository's **Security** tab
and choose **Report a vulnerability**. Include the Heph version, your
operating system, steps to reproduce, and the impact you observed.

You will get a response as soon as possible. Please allow time for a fix to
be released before disclosing the issue publicly.

## Security model

Heph is a single-user tool for your own machine. Keep this in mind when
judging whether something is a vulnerability:

- Heph has **no authentication**. It binds to `127.0.0.1` by default; anyone
  who can reach its address can use every feature.
- **Running tests, code quality checks and security scans executes
  commands** on the machine with the permissions of the user running Heph.
  This is intended behavior, not a vulnerability.
- Runs execute in the background and can be stopped; stopping kills the process (and removes the container in Docker mode). Runs in progress at shutdown are saved as stopped. History stores output of the last 20 runs per kind in the local database.
- With a **Docker image** set, commands run in a container with the project
  mounted at `/work` (read-only for security scans). A container is not a
  full sandbox: tests still run the project's own code with access to that
  directory and the network.
- The **Docker page** runs `trivy` on registered project directories, on paths
  you enter, and on image names you enter. It never builds or runs images or
  Dockerfiles. Entered paths are only read by Trivy, and findings, not file
  contents, are shown. Image names are validated so they cannot be read as
  options.
- **Stress tests** only target loopback and private network addresses and
  never follow redirects. A way to aim a stress test at a public address
  **is** a vulnerability.
- Security scans never store secret values found in a project, only the rule,
  file and line. Raw scanner output is shown as the scanner printed it.
- Heph rejects requests with a non-local `Host` header when bound to
  loopback (DNS rebinding) and rejects cross-origin state-changing requests
  (CSRF). Bypasses of these protections **are** vulnerabilities.
- Heph itself must never write to or delete from registered project
  directories. Language scanning must not follow symbolic links out of the
  project. Violations of either are vulnerabilities.
