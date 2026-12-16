# RSS sources: "Download in Gardarr" button

`grab-button.html` is a minimal example of the **push trigger** for a custom
reader UI: each article carries its reader item ID, and the button asks
Gardarr to download it. See `backend/docs/RSS_SOURCES.md`.

The API token must have the **write** scope. It can only call the push trigger
and read the grab history, but still keep it out of public pages: serve this
from a private UI or call the endpoint from your UI's backend.

If the UI runs in the browser on another origin, add that origin to Gardarr's
`APP_DOMAINS` (comma-separated) so CORS allows the call, or proxy the call
through the UI's own server.
