---
name: vault
description: Sign in to a web site with a login the user saved in the vault. Use when a page asks for a user name and password.
---

# Signing in with a saved login

The user keeps logins in a vault. You can use the ones they allowed for you. You never see a password, and you never need one.

## Steps

1. Open the site's sign-in page with `browser`.
2. Call `{"action":"login","login":"<label>"}`. If you do not know the label, call `vault` first: it lists the labels and their sites.
3. The user is asked to allow it. Then the user name and the password are typed for you. The result says "Filled the saved login for …".
4. Click the sign-in button.

## Rules

- Never ask the user for a password in the chat. Never type a password yourself.
- A saved login works only on its own site. If the result says the page is another site, do not type a password yourself. If the site redirected, tell the user to add the page's site to the saved login. Otherwise open the sign-in page of the login's site.
- If the user does not allow it, stop and tell them. Do not try again.
- If no saved login fits, tell the user they can add one in the vault and allow it for you.

## Example

User: "What is my balance on example.org?"

```
{"action":"open","url":"https://example.org/login"}
{"action":"login","login":"Example"}
{"action":"click","ref":"Sign in"}
```

Then read the page that opens and answer from it.
