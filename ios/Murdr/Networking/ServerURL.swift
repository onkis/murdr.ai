import Foundation

/// The address of a murdr.ai instance.
///
/// murdr.ai is self-hosted, so there is no address to compile in: the person
/// types their team's server on the login screen. The last one typed is
/// remembered here to pre-fill that field; signed-in servers are in `ServerList`.
///
/// `UserDefaults` reads `-key value` pairs off the launch arguments, so the
/// field can be pre-filled from the command line:
///
///     xcrun simctl launch <device> ai.murdr.app -api.baseURL http://localhost:3000
enum ServerURL {
    static let defaultsKey = "api.baseURL"

    static var stored: URL? {
        UserDefaults.standard.string(forKey: defaultsKey).flatMap(normalize)
    }

    static func store(_ url: URL) {
        UserDefaults.standard.set(url.absoluteString, forKey: defaultsKey)
    }

    /// Turns what someone typed into an origin: scheme, host and port only.
    ///
    /// Spellings of the same origin give the same URL (lowercase host, no
    /// default port), because the URL is what identifies a saved server.
    ///
    /// A missing scheme becomes `https`, except for loopback and LAN-style
    /// hosts, which are almost always a dev server on plain `http` (the only
    /// kind App Transport Security lets through — see `Config/Info.plist`).
    static func normalize(_ raw: String) -> URL? {
        var text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return nil }

        if !text.contains("://") {
            let authority = text.split(separator: "/").first.map(String.init) ?? text
            let host = authority.split(separator: ":").first.map(String.init) ?? authority
            text = (isLocal(host) ? "http://" : "https://") + text
        }

        guard var components = URLComponents(string: text),
              let scheme = components.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let host = components.host, !host.isEmpty
        else { return nil }

        components.scheme = scheme
        components.encodedHost = components.encodedHost?.lowercased()
        if components.port == (scheme == "https" ? 443 : 80) { components.port = nil }
        components.path = ""
        components.query = nil
        components.fragment = nil
        components.user = nil
        components.password = nil
        return components.url
    }

    /// How a server is named on screen: its host, and the port if unusual.
    static func label(for url: URL) -> String {
        let host = url.host() ?? url.absoluteString
        return url.port.map { "\(host):\($0)" } ?? host
    }

    private static func isLocal(_ host: String) -> Bool {
        let lowered = host.lowercased()
        return lowered == "localhost"
            || lowered.hasSuffix(".local")
            || (!lowered.isEmpty && lowered.allSatisfy { $0.isNumber || $0 == "." })
    }
}
