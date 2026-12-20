# Assistants privacy policy

Effective 22 December 2026

This policy covers the standalone Personal Activity Viewer (`oura-today`)
and the separate Oura connection in self-hosted Assistants.

## Personal Activity Viewer

The viewer runs on your computer. You enter your OAuth app credentials on
a local page, sign in with Oura and choose which permissions to grant.
The viewer requests the `daily` and `workout` permissions. It contacts Oura
directly to exchange the authorization code and retrieve daily activity
and workout records. It displays today's steps, total and active calorie
estimates, workout types, start times and estimated workout calories.

The viewer sends no readings to Assistants, AI providers, analytics services
or project maintainers. It does not sell data or use it for advertising.
It processes credentials, tokens and readings in memory without writing
them to files or request logs. It exits after serving the results. An
unfinished setup expires after about 15 minutes.

Close the results tab when you finish. Your browser may keep a history of
visited URLs, including the authorization callback. Clear that history on
shared devices. To withdraw permission, revoke the app in your Oura account.
Closing the viewer does not revoke the grant or delete records held by Oura.

## Separate Assistants server connection

**Leave the REST-based bot connection disabled.** It sends API results to
an AI model. The viewer works independently and needs no bot or server.

The person running the server controls the connection,
the bots and the choice of AI provider. The project maintainers do not receive
your readings just because you install the software.

### What the server connection reads and why

You sign in with Oura and choose which permissions to grant. Assistants uses
OAuth credentials and tokens to request data on your behalf. The server stores
these credentials in its private configuration directory. The bot receives
results without the OAuth credentials.

A bot with the Oura skill can request up to 14 days of activity and workouts,
including steps, dates, durations and estimated calorie burn. A health summary
can also include profile details, sleep, readiness, stress, blood oxygen and
cardiovascular measurements, depending on your permissions. The bot uses
these results to answer your questions. For example, it can compare estimated
energy expenditure with meals and goals you provide.

### Who can see server data

- Every bot with the Oura skill on the server uses the same connected account.
  A scheduled task can also invoke an enabled bot. Only enable the skill on
  bots you control.
- Tool results become part of the conversation sent to the configured AI
  model. With a remote model, the routing service and model provider may
  receive those results along with your messages. Check their processing
  and retention terms before connecting.
- People with access to the server or your chat history may see readings.
  Anyone with a public chat link can see the content included in that copy.
  Keep health conversations private.

This integration is for personal use. It does not sell readings or use them
for advertising. Do not send Oura data to services that use it for training
or other purposes prohibited by the [Oura API agreement](https://cloud.ouraring.com/legal/api-agreement).

## Storage, access and deletion

For the separate server connection, Assistants can retain tool
results and replies in regular chat history. There is no separate automatic
expiry for Oura readings in those chats.

You can review results in your chats. To stop future requests, remove the
skill from all bots and revoke the application's access in your Oura account.
Revocation alone leaves existing copies in place.

To remove existing data, delete affected chats, clear their trash and revoke
any public shares separately. Remove exported copies and check bot memory,
synced devices and backups. The server operator must remove stored credentials
from the server's Oura configuration when disconnecting permanently. External
providers control their own copies and deletion procedures.

## Contact

For access, withdrawal or deletion requests, contact the operator at the
contact email registered for the OAuth application. For a personal installation
you operate yourself, you control these actions directly. Keep health details,
tokens and authorization codes out of public issue reports.

See the [terms of service](terms.md).
