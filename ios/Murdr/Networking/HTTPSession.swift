import Foundation

/// The one `URLSession` the app uses.
///
/// Two things differ from `URLSession.shared`:
///
/// - **Redirects are not followed.** The sign-in endpoints answer with
///   redirects whose status and `Location` are the result (see
///   `LoginResponse`), and following them would replace that answer with an
///   HTML page.
/// - **Cookies are not managed by the session.** The session cookie is the
///   app's credential, so it is kept in the Keychain and attached to each
///   request explicitly (`SessionCookie`), the way a bearer token would be.
///   Nothing is left in a cookie jar to go stale or be sent to another host.
enum HTTPSession {
    static let shared: URLSession = {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.httpShouldSetCookies = false
        configuration.httpCookieAcceptPolicy = .never
        configuration.httpCookieStorage = nil
        return URLSession(configuration: configuration, delegate: RedirectRefuser(), delegateQueue: nil)
    }()
}

private final class RedirectRefuser: NSObject, URLSessionTaskDelegate {
    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest
    ) async -> URLRequest? {
        nil
    }
}
