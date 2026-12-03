package daemon

// StatusPath answers a terminal's `mini status` with each server as the running mini sees it,
// which can differ from what the terminal sees: mini keeps the environment it started with.
const StatusPath = "/status"
