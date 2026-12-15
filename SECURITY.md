# Reporting a security issue

Use the repository's **Security → Report a vulnerability** form for private reports. If the form is unavailable, request a private contact channel in an issue without disclosing sensitive details.

Include the ImageBudget version, operating system, transport and a minimal synthetic reproduction. Never upload access tokens, copied request headers, user configuration files, chat histories or private screenshots.

## Operating boundaries

ImageBudget processes request headers and images in memory. Use it only on a trusted single-user host, bind it to loopback and point it at a trusted provider. Do not expose its listener on a public network. The cache size controls cached results only. Request buffers and decoded images consume additional memory.

Release candidates are unsigned. SHA-256 checksums detect file corruption. If you need to verify the source, inspect the repository and build the executable locally.
