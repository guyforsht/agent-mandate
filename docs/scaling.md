# Notes for scaling

Ideas for a real product. None of this is built. Only the cleanup of the revocation list may
come up in this project, in stage 2.
Decisions we did make are in `decisions.md`.

## Required before any public release: passkeys

The project must not be opened to real people while a person proves who they are with a secret.

- **Why:** a secret can be copied. Whoever has it, including an agent, can issue mandates in
  that person's name, without the person being there. Then the limits we put on agents mean
  nothing, because the agent can write its own permission.
- **What a passkey changes:** the person approves with a fingerprint or face on their own
  device. The fingerprint never leaves the device. It unlocks a private key there, which signs
  a random challenge. The broker stores only a public key, so there is nothing useful to steal.
- **What it does not solve:** a person can still approve something they did not understand,
  and a lost device needs a recovery process.
- **What it needs:** a web page, device registration and a WebAuthn library. The code that
  recognizes people is in its own package, so issuing and revoking should not need to change.

## Signing key

- **Here:** a local key file that only the broker can read. This is enough for fake data on
  one machine.
- **At scale:** a key management service (KMS) or dedicated hardware. The broker sends data
  and gets a signature back, but never sees the key.
- **What it does not solve:** someone who controls the broker can still ask for signatures
  while they are inside. They cannot take the key with them.
- **If a key leaks:** replace it. Every mandate signed with the old key stops working.

## Separate signing from checking

- Checking needs only the public key, so it can run in a different service.
- A small service signs and talks only to people. Another service checks and talks to agents.
- Breaking into the service that agents can reach would then not give a key that can sign.
- This is why `Sign` takes only the private key and `Verify` takes only the public key.

## Richer permissions

- `actions` is a plain list of names. It cannot say "up to 500", "only once" or "only if the
  claim is closed".
- Extend it only after experiments with a real agent show what is missing.

## Cleaning the revocation list

- The list only grows, because nothing removes old rows yet. At the size of the demo this does
  not matter. Each row has the time of the revoke, so a cleanup can be added later.
- An id may be removed only after its mandate has expired. Removing it earlier would make the
  revoked mandate work again.
- A revoke request contains only the id, so the list does not know when the mandate expires.
  Mandates live for 30 days at most, so an id can be removed 30 days after it was revoked.
