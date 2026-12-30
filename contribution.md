# Contribute to PocketDeploy

[Try the browser app](https://rawcdn.githack.com/sarang-sketch/Pocket-Deploy/cd3d49466de435df49f8003e43497483f1468743/) · [Open an issue](https://github.com/sarang-sketch/Pocket-Deploy/issues/new/choose) · [Build and test](CONTRIBUTING.md)

You can help without writing code. Try Weekend vote on a phone, switch from
Before to After, mark a spot, and copy your note. Tell us which step was
confusing, the device and browser you used, and what you expected instead.
For desktop QR reviews, include the operating system and whether you were on
Wi-Fi or a hotspot. Omit invitations, private links, source code and real notes.

## Send a change

1. Check [open issues](https://github.com/sarang-sketch/Pocket-Deploy/issues).
   For a larger feature, describe one user problem and how someone could
   tell it was fixed. Agree on scope before adding dependencies or services.
2. Fork the repository. Clone your fork, create a branch and make one focused
   change. Keep examples synthetic and preserve the MIT and asset licenses.
3. Follow the [developer setup](CONTRIBUTING.md#before-opening-a-pull-request).
   For the browser edition, run `node tests/browser/web.mjs` from the root
   after installing the browser dependencies. For desktop changes, run the Go
   checks and the affected browser suites. Add a regression for a fixed bug.
4. Open a pull request to `main`. Include the problem, a short before/after
   example, how to reproduce it, tests run and any untested platforms.
   Linking a public issue is enough; no account outside GitHub is required.

## Good first contributions

- **Accessibility:** complete an entire review with the keyboard. Report the
  first unreachable control and verify that focus returns after closing a dialog.
- **Offline exports:** add a tiny example with a real local dependency. Check
  that the standalone page works offline or strict export rejects it clearly.
- **Device coverage:** test a phone over a hotspot. Record time to the first
  page, note placement after rotation and whether Stop retires the link.

Keep discussions respectful and specific. Report sensitive security issues
privately to the maintainers, without opening a public reproduction.
Contributions are distributed under the [MIT license](LICENSE).
