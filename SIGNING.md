# Code signing

The agent is an unsigned executable unless it is signed as part of a release. On a
plain Windows machine an unsigned exe runs after a one-time SmartScreen *More info →
Run anyway*. On a machine with an Attack Surface Reduction (ASR) policy that blocks
new or low-prevalence executables (common on corporate-managed laptops), an unsigned,
freshly built exe is blocked outright until it is signed or allow-listed.

This project is MIT-licensed and public, which makes it eligible for **free** code
signing from the **SignPath Foundation**, whose certificate is publicly trusted.

## Option A — SignPath Foundation (free, for this open-source project)

SignPath.io signs open-source release builds at no cost through the SignPath
Foundation programme. The certificate is a publicly trusted OV/organisation
certificate, so signed builds carry real reputation on any machine, not only ones
you manage.

1. Publish this repository publicly on GitHub with the `LICENSE` file present.
2. Apply at <https://signpath.org/apply> (SignPath Foundation, "open source"). They
   review the project; approval creates an organization for you on SignPath.io.
3. In the SignPath organization, create:
   - a **project** with slug `remoteassist`,
   - an **artifact configuration** (slug `remoteassist-exe`) describing the `.exe`,
   - a **signing policy** (slug `release-signing`) for release signing.
   Adjust the slugs here and in `.github/workflows/build.yml` to match if you choose
   different names.
4. In GitHub → Settings → Secrets and variables → Actions, add:
   - secret `SIGNPATH_API_TOKEN` — the SignPath CI user token,
   - variable `SIGNPATH_ORGANIZATION_ID` — your SignPath organization id,
   - variable `SERVER_URL` — the server the agent connects to, e.g.
     `https://support.example.com`.
5. Push a tag such as `v1.0.0`. The `build` job compiles and the `sign` job submits
   the exe to SignPath, which returns it signed as the `RemoteAssist-signed` artifact.
6. Put the signed `RemoteAssist.exe` on the server at the `agent_path` in the config
   (`/var/lib/remoteassist/agent/RemoteAssist.exe`). Verify with
   `Get-AuthenticodeSignature .\RemoteAssist.exe` on Windows; `Status` should be `Valid`.

The one-time token the server adds to the download file name does not affect the
signature: the server renames the file at download time and never alters its bytes,
so an Authenticode signature stays valid.

## Option B — self-signed, for machines you manage

Free, but trusted only where you install the certificate. Useful for an managed
fleet; useless on a stranger's PC. Create a code-signing certificate, sign the exe,
and deploy the certificate's public part to the **Trusted Publishers** store on
managed endpoints through Intune or Group Policy. See your MDM documentation.

## Option C — paid certificate

Azure Trusted Signing (about $10/month, immediate reputation, signs from CI) or an
EV/OV certificate on a hardware token or cloud HSM. Only needed if you do not want to
open-source the project. With Azure Trusted Signing, replace the `sign` job with a
call to `azuresigntool`.

## For managed endpoints regardless of signing

For an approved internal tool, the cleanest fix on managed machines is for your IT team
to add the agent to the ASR allow-list in Intune, by the SignPath publisher once it
is signed, or by file hash. Signing and allow-listing are complementary: signing
helps everywhere, the allow-list entry removes any residual prompt on the fleet.
