package templates

import "regexp"

// AvatarURL is where the local copy of the avatar is published, relative to the
// site root. The bytes ship in the embedded static assets, so a build never
// fetches it.
const AvatarURL = "static/avatar/avatar.png"

// gravatarURL matches one Gravatar avatar reference, with or without the
// ?s=<size> query the design package appends. The hash is part of the path, so
// a fixed host replacement would not do.
var gravatarURL = regexp.MustCompile(`https://www\.gravatar\.com/avatar/[0-9a-f]+(\?s=\d+)?`)

// localizeAvatar points every Gravatar reference in design-generated markup at
// the copy shipped with this site.
//
// The design package hardcodes those URLs and is shared by every outpost, so
// the rewrite belongs here rather than in that repository. One file serves all
// the sizes, which is why the ?s=<size> queries are dropped along with the host:
// they would otherwise only multiply cache entries for the same image.
func localizeAvatar(html string) string {
	return gravatarURL.ReplaceAllString(html, "/"+AvatarURL)
}
