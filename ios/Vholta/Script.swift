#if DEBUG
import WebKit

/// Only in test builds: runs the scripts that appear in a folder (VHOLTA_TEST) inside the page, and writes
/// next to each one what it returned. So ios/test can use the app without hands.
enum Script {
    private static var clock: Timer?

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
                    case .success(let v): out["ok"] = v is NSNull ? nil : v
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
