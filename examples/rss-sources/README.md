# RSS sources: "Download in Gardarr" button

`grab-button.html` is a minimal example of the **push trigger** for a custom
reader UI: each article carries its reader item ID, and the button asks
Gardarr to download it. See `backend/docs/RSS_SOURCES.md`.

The API token must have the **write** scope. Of the RSS endpoints, it reaches
only the push trigger, the grab history and the item candidates. It keeps the
write scope on the rest of the API, though: workers, torrents (including
deleting them), tags and categories. Anyone who can read this page can read the
token, and serving the page privately does not narrow what the token can do. The
safest setup calls the endpoint from your UI's backend, so the token never
reaches the browser.

If the UI runs in the browser on another origin, add that origin to Gardarr's
`APP_DOMAINS` (comma-separated) so CORS allows the call, or proxy the call
through the UI's own server.
