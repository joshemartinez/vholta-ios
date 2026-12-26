#if DEBUG
import WebKit

/// Only in test builds: runs the scripts that appear in a folder (VHOLTA_TEST) inside the page, and writes
/// next to each one what it returned. So ios/test can use the app without hands.
enum Script {
    private static var clock: Timer?

    /// Tells us what the page complains about.
    static let ears = """
    (() => {
      const post = (text) => webkit.messageHandlers.vholta.postMessage({ op: 'log', text: String(text).slice(0, 2000) });
      for (const k of ['error', 'warn']) { const old = console[k]; console[k] = (...a) => { post(k + ' ' + a.map((x) => x?.stack ? x + ' ' + x.stack : x).join(' ')); old.apply(console, a); }; }
      addEventListener('error', (e) => post('error ' + (e.message ?? 'could not load ' + (e.target?.src ?? e.target?.href)) + ' ' + (e.error?.stack ?? '')), true);
      addEventListener('unhandledrejection', (e) => post('rejection ' + e.reason + ' ' + (e.reason?.stack ?? '')));
      addEventListener('securitypolicyviolation', (e) => post('policy ' + e.violatedDirective + ' ' + e.blockedURI));
    })();
    """

    static func log(_ text: String) { fputs("[page] \(text)\n", stderr) }

    static func run(on web: WKWebView) {
        guard let dir = ProcessInfo.processInfo.environment["VHOLTA_TEST"].map({ URL(fileURLWithPath: $0) }) else { return }
        try? Data().write(to: dir.appendingPathComponent("ready"))
        guard clock == nil else { return }
        clock = Timer.scheduledTimer(withTimeInterval: 0.1, repeats: true) { _ in
            for file in (try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil)) ?? [] where file.pathExtension == "js" {
                guard let code = try? String(contentsOf: file, encoding: .utf8) else { continue }
                try? FileManager.default.removeItem(at: file)
                let to = file.deletingPathExtension().appendingPathExtension("json")
                web.callAsyncJavaScript(code, arguments: [:], in: nil, in: .page) { r in
                    var out: [String: Any] = [:]
                    switch r {
                    case .success(let v): if JSONSerialization.isValidJSONObject([v]) { out["ok"] = v } // "undefined" is not
                    case .failure(let e):
                        let why = (e as NSError).userInfo
                        out["error"] = "\(why["WKJavaScriptExceptionMessage"] ?? e.localizedDescription)"
                    }
                    try? Page.json(out).write(to: to, atomically: true, encoding: .utf8)
                }
            }
        }
    }
}
#endif
