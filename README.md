# go-pwc

A parallel web crawler written in Go.

## Usage

Run the crawler with a starting URL:

```bash
go run . https://it.works
```

To customize its behavior, place flags before the URL:

```bash
go run . -maxDepth=3 -requestInterval=500ms -burstCapacity=1 https://it.works
```

## Available flags

| Flag | Default | Description |
|---|---|---|
| `-h` | — | Show available flags and help. |
| `-maxDepth` | `5` | Maximum crawl depth. The starting page is depth 1; its linked pages are depth 2. |
| `-shutdownTimeout` | `10s` | After stopping with Ctrl+C, allow active page loads this much long to finish before canceling them. |
| `-requestInterval` | `200ms` | Controls how frequently page loads may start. With burst capacity 1, new loads start roughly this far apart. |
| `-burstCapacity` | `1` | Maximum number of page loads allowed to start together, at startup or after an idle period. |

Shutdown timeout may be zero, which cancels active page loads without a grace period.

Duration values include a unit, such as `200ms`, `1s`, or `1m`.

## Loading pace

The defaults allow one new page load approximately every 200 milliseconds.
Several pages can still be loading at the same time if individual loads take longer.

Increasing burst capacity allows groups of page loads to start together.
It does not increase the sustained loading rate; that is controlled by
`-requestInterval`.

The rate limit is shared across the crawl and also applies when following redirects.