package gateway

import (
	"net"
	"net/netip"
	"strconv"
	"strings"
)

type serviceRule struct {
	family   string
	behavior string
	suffixes []string
}

var serviceRules = []serviceRule{
	{"openai", "protected", []string{"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com", "oaistatsig.com", "cdn.openaimerge.com"}},
	{"anthropic", "protected", []string{"anthropic.com", "claude.ai", "claudeusercontent.com", "claude.com"}},
	{"copilot", "protected", []string{"githubcopilot.com", "copilot-proxy.githubusercontent.com", "copilot-telemetry.githubusercontent.com"}},
	{"gemini", "protected", []string{"gemini.google.com", "aistudio.google.com", "generativelanguage.googleapis.com", "cloudcode-pa.googleapis.com", "businessaicode.googleapis.com", "jules.google.com", "antigravity.google"}},
	{"cursor", "protected", []string{"cursor.com", "cursor.sh", "cursorapi.com"}},
	{"windsurf", "protected", []string{"windsurf.com", "codeium.com"}},
	{"xai", "protected", []string{"grok.com", "x.ai"}},
	{"deepseek", "protected", []string{"deepseek.com"}},
	{"perplexity", "protected", []string{"perplexity.ai", "perplexity.com"}},
	{"mistral", "protected", []string{"mistral.ai"}},
	{"openrouter", "protected", []string{"openrouter.ai"}},
	{"poe", "protected", []string{"poe.com"}},
	{"cohere", "protected", []string{"cohere.com", "cohere.ai"}},
	{"qwen", "protected", []string{"qwen.ai", "qwenlm.ai", "dashscope.aliyuncs.com"}},
	{"huggingface-inference", "protected", []string{"api-inference.huggingface.co", "router.huggingface.co", "api.endpoints.huggingface.cloud"}},
	{"together", "protected", []string{"api.together.xyz", "together.ai"}},
	{"groq", "protected", []string{"api.groq.com", "console.groq.com"}},
	{"fireworks", "protected", []string{"api.fireworks.ai"}},
	{"cerebras", "protected", []string{"api.cerebras.ai", "cloud.cerebras.ai"}},
	{"replicate", "protected", []string{"replicate.com"}},
	{"microsoft-copilot", "protected", []string{"copilot.microsoft.com", "copilot.cloud.microsoft"}},
	{"replit", "protected", []string{"replit.com"}},
	{"lovable", "protected", []string{"lovable.dev"}},
	{"bolt", "protected", []string{"bolt.new"}},
	{"v0", "protected", []string{"v0.dev", "v0.app"}},
	{"notion", "protected", []string{"notion.so", "notion.com"}},
	{"figma", "protected", []string{"figma.com"}},
	{"linear", "protected", []string{"linear.app"}},
	{"authentication", "protected", []string{"accounts.google.com", "oauth2.googleapis.com", "login.microsoftonline.com", "login.live.com", "login.microsoft.com", "account.microsoft.com", "account.apple.com", "appleid.apple.com", "idmsa.apple.com", "auth0.com", "okta.com", "onelogin.com"}},
	{"paypal", "protected", []string{"paypal.com", "paypalobjects.com"}},
	{"stripe", "protected", []string{"stripe.com", "stripeassets.com"}},
	{"wise", "protected", []string{"wise.com", "transferwise.com"}},
	{"aws-console", "protected", []string{"console.aws.amazon.com", "signin.aws.amazon.com"}},
	{"google-cloud-console", "protected", []string{"console.cloud.google.com"}},
	{"azure-console", "protected", []string{"portal.azure.com"}},
	{"cloudflare-console", "protected", []string{"dash.cloudflare.com"}},
	{"teamviewer", "protected", []string{"teamviewer.com"}},
	{"anydesk", "protected", []string{"anydesk.com"}},
	{"rustdesk", "protected", []string{"rustdesk.com"}},
	{"tailscale", "protected", []string{"tailscale.com"}},
	{"youtube", "throughput", []string{"youtube.com", "youtu.be", "googlevideo.com", "ytimg.com", "youtube-nocookie.com", "youtubei.googleapis.com", "youtube.googleapis.com"}},
	{"twitch", "throughput", []string{"twitch.tv", "ttvnw.net", "jtvnw.net", "twitchcdn.net"}},
	{"netflix", "throughput", []string{"netflix.com", "nflxvideo.net", "nflximg.net", "nflximg.com", "nflxso.net", "nflxext.com"}},
	{"disney-plus", "throughput", []string{"disneyplus.com", "disney-plus.net"}},
	{"prime-video", "throughput", []string{"primevideo.com", "amazonvideo.com"}},
	{"max-video", "throughput", []string{"max.com", "hbomax.com"}},
	{"vimeo", "throughput", []string{"vimeo.com", "vimeocdn.com"}},
	{"tiktok", "throughput", []string{"tiktok.com", "tiktokcdn.com", "tiktokv.com", "tiktokcdn-us.com"}},
	{"spotify", "throughput", []string{"spotify.com", "scdn.co", "spotifycdn.com"}},
	{"soundcloud", "throughput", []string{"soundcloud.com", "sndcdn.com"}},
	{"apple-media", "throughput", []string{"music.apple.com", "tv.apple.com", "audio-ssl.itunes.apple.com", "video-ssl.itunes.apple.com"}},
	{"kick", "throughput", []string{"kick.com"}},
	{"google-drive", "throughput", []string{"drive.google.com", "drive.usercontent.google.com", "drive.googleapis.com"}},
	{"dropbox", "throughput", []string{"dropbox.com", "dropboxapi.com", "dropboxusercontent.com", "dropboxstatic.com"}},
	{"onedrive", "throughput", []string{"onedrive.live.com", "onedrive.com", "1drv.ms", "1drv.com"}},
	{"mega", "throughput", []string{"mega.nz", "mega.io"}},
	{"box-storage", "throughput", []string{"box.com", "boxcloud.com"}},
	{"wetransfer", "throughput", []string{"wetransfer.com", "we.tl"}},
	{"icloud", "reliable", []string{"icloud.com", "icloud-content.com", "icloud.com.cn"}},
	{"telegram", "latency", []string{"telegram.org", "t.me", "telegram.me", "telegra.ph", "telesco.pe", "telegram.dog", "tdesktop.com", "graph.org"}},
	{"discord", "latency", []string{"discord.com", "discord.gg", "discordapp.com", "discordapp.net", "discord.media", "discordcdn.com"}},
	{"whatsapp", "latency", []string{"whatsapp.com", "whatsapp.net", "wa.me"}},
	{"signal", "latency", []string{"signal.org", "signal.art", "signal.group"}},
	{"slack", "latency", []string{"slack.com", "slack-edge.com", "slack-msgs.com", "slack-imgs.com"}},
	{"zoom", "latency", []string{"zoom.us", "zoom.com", "zoomgov.com"}},
	{"google-meet", "latency", []string{"meet.google.com", "meet.googleapis.com"}},
	{"teams", "latency", []string{"teams.microsoft.com", "teams.cloud.microsoft", "lync.com", "skype.com", "skypeassets.com"}},
	{"messenger", "latency", []string{"messenger.com"}},
	{"line", "latency", []string{"line.me", "line-apps.com", "line-scdn.net"}},
	{"viber", "latency", []string{"viber.com"}},
	{"wechat", "latency", []string{"wechat.com", "weixin.qq.com"}},
	{"mattermost", "latency", []string{"mattermost.com"}},
	{"development", "reliable", []string{"github.com", "githubusercontent.com", "githubassets.com", "gitlab.com", "bitbucket.org", "bitbucket.io", "codeberg.org", "git.sr.ht", "sourcehut.org", "gitee.com", "code.google.com"}},
	{"npm", "throughput", []string{"npmjs.org", "npmjs.com", "registry.yarnpkg.com"}},
	{"pypi", "throughput", []string{"pypi.org", "pythonhosted.org", "pypi.python.org"}},
	{"container-registry", "throughput", []string{"docker.io", "docker.com", "ghcr.io", "quay.io", "registry.k8s.io", "mcr.microsoft.com", "gcr.io", "azurecr.io", "docker.pkg.github.com", "containers.pkg.github.com"}},
	{"maven", "throughput", []string{"repo.maven.apache.org", "repo1.maven.org", "plugins.gradle.org", "services.gradle.org", "downloads.gradle.org", "maven.google.com", "repo.gradle.org", "repo.spring.io"}},
	{"nuget", "throughput", []string{"nuget.org"}},
	{"rust", "throughput", []string{"crates.io", "static.rust-lang.org"}},
	{"go-modules", "throughput", []string{"proxy.golang.org", "sum.golang.org", "goproxy.io"}},
	{"flutter", "throughput", []string{"pub.dev", "pub.dartlang.org", "flutter.dev", "dart.dev"}},
	{"rubygems", "throughput", []string{"rubygems.org"}},
	{"packagist", "throughput", []string{"packagist.org"}},
	{"composer", "throughput", []string{"getcomposer.org"}},
	{"conda", "throughput", []string{"anaconda.org", "anaconda.com"}},
	{"huggingface", "throughput", []string{"huggingface.co", "hf.co", "hf-xet.com"}},
	{"ollama", "throughput", []string{"ollama.com"}},
	{"linux-updates", "throughput", []string{"deb.debian.org", "security.debian.org", "archive.ubuntu.com", "security.ubuntu.com", "packages.microsoft.com", "download.fedoraproject.org", "mirrors.fedoraproject.org", "dl.fedoraproject.org", "archlinux.org", "dl.rockylinux.org", "download.opensuse.org"}},
	{"windows-updates", "throughput", []string{"windowsupdate.com", "update.microsoft.com", "delivery.mp.microsoft.com", "download.microsoft.com"}},
	{"vscode", "throughput", []string{"marketplace.visualstudio.com", "vscode.blob.core.windows.net", "vscode.download.prss.microsoft.com", "vscode-unpkg.net", "vscode-cdn.net", "vscode.dev", "visualstudio.microsoft.com"}},
	{"jetbrains", "throughput", []string{"plugins.jetbrains.com", "download.jetbrains.com", "download-cdn.jetbrains.com"}},
	{"android-tools", "throughput", []string{"dl-ssl.google.com", "dl.google.com", "developer.android.com"}},
	{"steam", "throughput", []string{"steampowered.com", "steamcontent.com", "steamstatic.com", "steamcommunity.com", "steamserver.net"}},
	{"epic", "throughput", []string{"epicgames.com", "unrealengine.com", "epicgamescdn.com"}},
	{"battle-net", "throughput", []string{"battle.net", "blizzard.com", "blzstatic.com"}},
	{"xbox", "throughput", []string{"xbox.com", "xboxlive.com"}},
	{"playstation", "throughput", []string{"playstation.com", "playstation.net"}},
	{"instagram", "throughput", []string{"instagram.com", "cdninstagram.com"}},
	{"facebook", "balanced", []string{"facebook.com", "fb.com", "fbcdn.net", "fbsbx.com"}},
	{"x-social", "balanced", []string{"x.com", "twitter.com", "twimg.com", "t.co"}},
	{"reddit", "balanced", []string{"reddit.com", "redd.it", "redditmedia.com", "redditstatic.com"}},
	{"linkedin", "balanced", []string{"linkedin.com", "licdn.com"}},
	{"pinterest", "balanced", []string{"pinterest.com", "pinimg.com"}},
	{"snapchat", "balanced", []string{"snapchat.com", "sc-cdn.net"}},
	{"threads", "balanced", []string{"threads.net", "threads.com"}},
	{"bluesky", "balanced", []string{"bsky.app", "bsky.social", "bsky.network"}},
	{"mastodon", "balanced", []string{"mastodon.social", "mastodon.online"}},
	{"search", "balanced", []string{"bing.com", "duckduckgo.com", "search.brave.com", "www.google.com"}},
	{"wikipedia", "balanced", []string{"wikipedia.org", "wikimedia.org", "wikidata.org"}},
	{"email", "reliable", []string{"mail.google.com", "gmail.com", "gmail.googleapis.com", "outlook.com", "outlook.office.com", "outlook.office365.com", "mail.yahoo.com"}},
	{"office", "reliable", []string{"office.com", "office365.com", "microsoft365.com", "office.net", "sharepoint.com"}},
	{"collaboration", "reliable", []string{"docs.google.com", "sheets.google.com", "slides.google.com", "calendar.google.com"}},
	{"cloud-tools", "reliable", []string{"vercel.com", "netlify.com", "digitalocean.com", "render.com", "railway.app", "heroku.com", "fly.io"}},
	{"atlassian", "reliable", []string{"atlassian.com", "atlassian.net", "trello.com"}},
	{"sentry", "reliable", []string{"sentry.io"}},
	{"kimi", "protected", []string{"kimi.com", "moonshot.ai", "moonshot.cn"}},
	{"z-ai", "protected", []string{"z.ai", "bigmodel.cn", "chatglm.cn"}},
	{"manus", "protected", []string{"manus.im", "manus.ai"}},
	{"poetry", "throughput", []string{"python-poetry.org"}},
	{"nvidia", "throughput", []string{"download.nvidia.com"}},
	{"apple-updates", "throughput", []string{"swcdn.apple.com", "swdownload.apple.com", "updates.cdn-apple.com"}},
	{"jenkins", "throughput", []string{"updates.jenkins.io", "get.jenkins.io"}},
	{"grafana", "reliable", []string{"grafana.com", "grafana.net"}},
	{"proton-vpn", "reliable", []string{"protonvpn.com"}},
	{"proton-mail", "reliable", []string{"proton.me", "protonmail.com"}},
}

var serviceIndex, serviceFamilies = buildServiceIndex(serviceRules)

func buildServiceIndex(rules []serviceRule) (map[string]serviceBehavior, map[string]bool) {
	index := make(map[string]serviceBehavior)
	families := map[string]bool{"general": true, "remote-access": true}
	for _, rule := range rules {
		behavior := serviceBehavior{rule.family, rule.behavior, rule.behavior == "protected"}
		families[rule.family] = true
		for _, suffix := range rule.suffixes {
			index[suffix] = behavior
		}
	}
	return index, families
}

var telegramNetworks = []netip.Prefix{
	netip.MustParsePrefix("91.108.56.0/22"),
	netip.MustParsePrefix("91.108.4.0/22"),
	netip.MustParsePrefix("91.108.8.0/22"),
	netip.MustParsePrefix("91.108.16.0/22"),
	netip.MustParsePrefix("91.108.12.0/22"),
	netip.MustParsePrefix("149.154.160.0/20"),
	netip.MustParsePrefix("91.105.192.0/23"),
	netip.MustParsePrefix("91.108.20.0/22"),
	netip.MustParsePrefix("185.76.151.0/24"),
	netip.MustParsePrefix("2001:b28:f23d::/48"),
	netip.MustParsePrefix("2001:b28:f23f::/48"),
	netip.MustParsePrefix("2001:67c:4e8::/48"),
	netip.MustParsePrefix("2001:b28:f23c::/48"),
	netip.MustParsePrefix("2a0a:f280::/32"),
}

func validServiceHost(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	labelStart := 0
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c == '.' {
			if i == labelStart || i-labelStart > 63 || host[i-1] == '-' {
				return false
			}
			labelStart = i + 1
			continue
		}
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') || c == '-' && i == labelStart {
			return false
		}
	}
	return labelStart < len(host) && len(host)-labelStart <= 63 && host[len(host)-1] != '-'
}

func classifyService(target string) serviceBehavior {
	fallback := serviceBehavior{"general", "balanced", false}
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return fallback
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 || host == "" {
		return fallback
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return fallback
	}
	var address netip.Addr
	if strings.ContainsRune(host, ':') || host[0] >= '0' && host[0] <= '9' {
		address, _ = netip.ParseAddr(host)
	}
	if !address.IsValid() && !validServiceHost(host) {
		return fallback
	}
	switch number {
	case 22, 3389, 5900, 5985, 5986:
		return serviceBehavior{"remote-access", "protected", true}
	}
	if address.IsValid() {
		address = address.WithZone("").Unmap()
		for _, prefix := range telegramNetworks {
			if prefix.Contains(address) {
				return serviceBehavior{"telegram", "latency", false}
			}
		}
		return fallback
	}
	for {
		if behavior, ok := serviceIndex[host]; ok {
			return behavior
		}
		dot := strings.IndexByte(host, '.')
		if dot < 0 {
			return fallback
		}
		host = host[dot+1:]
	}
}

func knownServiceFamily(family string) bool {
	return serviceFamilies[family]
}
