# Security

## Report a security problem

**Please do not post the details in public,** in an issue, on Discord or anywhere else.

[Report it privately on GitHub](https://github.com/ibracorp/ibramenu/security/advisories/new).
Only the maintainers can read such a report.

It helps to say:

- which IBRAMENU it is about (the 2.x menu or the 3.0 web interface) and the version,
- what someone could do with the problem, and what they need for it (for example: be on the
  same network, or have an account),
- the steps to see it happen.

IBRAMENU is a community project that is looked after in spare time, so there is no promised
response time and no bug bounty. Reports are read, answered and fixed as fast as that allows,
and you are credited in the release notes if you want to be.

## Which versions get fixes

| Version | Fixes |
|---|---|
| 2.5, the stable menu | Yes |
| 2.4 and earlier | No. Update with `ibraupdate` |
| 3.0 previews | Only the newest preview. A fix comes with the next one |

## Notices for people who use IBRAMENU 2

Some apps installed with version 2.4 or earlier need a step from you that updating alone does
not do. The list, starting with the most urgent, is in the
[README](README.md#security).

## How IBRAMENU 3 is built to be safe

The preview's guide describes what the web interface may and may not do on your servers:
[how it works](https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/how-it-works.md), and
what to be careful with in [the preview notes](https://github.com/ibracorp/ibramenu/blob/v3/platform/PREVIEW.md).
