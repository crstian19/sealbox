package testctr

import "testing"

func TestMirror(t *testing.T) {
	const (
		mirror     = "ghcr.io/crstian19/sealbox/test-images"
		valkeyRef  = "valkey/valkey:9.1@sha256:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508"
		minioRef   = "cgr.dev/chainguard/minio@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e"
		valkeyWant = mirror + "/valkey@sha256:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508"
		minioWant  = mirror + "/minio@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e"
	)

	tests := []struct {
		name  string
		env   string
		image string
		want  string
	}{
		{
			name:  "mirror unset keeps the upstream reference",
			env:   "",
			image: valkeyRef,
			want:  valkeyRef,
		},
		{
			name:  "docker.io short name with tag and digest",
			env:   mirror,
			image: valkeyRef,
			want:  valkeyWant,
		},
		{
			name:  "third-party registry, digest only",
			env:   mirror,
			image: minioRef,
			want:  minioWant,
		},
		{
			name:  "docker.io prefix explicit",
			env:   mirror,
			image: "docker.io/valkey/valkey:9.1@sha256:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508",
			want:  valkeyWant,
		},
		{
			name:  "registry with a port",
			env:   mirror,
			image: "localhost:5000/team/minio@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
			want:  mirror + "/minio@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
		},
		{
			name:  "registry with a port and a tag",
			env:   mirror,
			image: "localhost:5000/team/minio:1@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
			want:  mirror + "/minio@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
		},
		{
			name:  "trailing slash on the mirror is trimmed",
			env:   mirror + "/",
			image: valkeyRef,
			want:  valkeyWant,
		},
		{
			name:  "reference without a digest stays upstream",
			env:   mirror,
			image: "valkey/valkey:9.1",
			want:  "valkey/valkey:9.1",
		},
		{
			name:  "unparseable reference stays upstream",
			env:   mirror,
			image: "not a reference",
			want:  "not a reference",
		},
		{
			name:  "empty mirror stays upstream",
			env:   "   ",
			image: valkeyRef,
			want:  valkeyRef,
		},
		// The mirror name is a bare basename, so two upstream paths that end
		// in the same basename collide on one mirror name. The rows pin the
		// collision: renaming a pinned image is the way out, not a rewrite of
		// Mirror.
		{
			name:  "a path ending in a shared basename maps to that basename",
			env:   mirror,
			image: "team-a/x@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
			want:  mirror + "/x@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
		},
		{
			name:  "a second path with the same basename collides on the same mirror name",
			env:   mirror,
			image: "team-b/x@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
			want:  mirror + "/x@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
		},
		// ghcr.io package paths may carry uppercase, and splitRef accepts it:
		// the basename is kept as it is.
		{
			name:  "uppercase repository keeps its basename",
			env:   mirror,
			image: "ghcr.io/Team/Image@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
			want:  mirror + "/Image@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
		},
		{
			name:  "a port that is not digits stays upstream",
			env:   mirror,
			image: "localhost:http/team/minio@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
			want:  "localhost:http/team/minio@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
		},
		{
			name:  "a host with a port and no path stays upstream",
			env:   mirror,
			image: "localhost:5000@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
			want:  "localhost:5000@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e",
		},
		{
			name:  "a digest algorithm that is not sha256 is still rewritten",
			env:   mirror,
			image: "valkey/valkey:9.1@sha512:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508",
			want:  mirror + "/valkey@sha512:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(mirrorEnv, tt.env)
			if got := Mirror(tt.image); got != tt.want {
				t.Errorf("Mirror(%q) = %q, want %q", tt.image, got, tt.want)
			}
		})
	}
}
