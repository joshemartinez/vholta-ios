import UIKit
import WebKit

/// Without the bar that Safari puts over the keyboard to go from one field to another.
private final class Web: WKWebView {
    override var inputAccessoryView: UIView? { nil }
}

/// The interface: the same page as on a computer. It outlives the screen.
final class Page: NSObject {
    static let scheme = "vholta", home = URL(string: "vholta://app/index.html")!
    private static let types = [
        "html": "text/html; charset=utf-8", "js": "text/javascript; charset=utf-8", "css": "text/css; charset=utf-8", "json": "application/json",
        "png": "image/png", "svg": "image/svg+xml", "woff2": "font/woff2", "mp3": "audio/mpeg", "wav": "audio/wav", "ogg": "audio/ogg", "wasm": "application/wasm",
    ]

    private(set) var web: WKWebView!
    private var ready = false, onScreen = false
    private var pendingOpen: String?
    private var can = ["bluetooth": Radio.allowed, "notices": false, "battery": true]
    private var live = Set<ObjectIdentifier>() // requests that the page still wants
    private let ui = Bundle.main.bundleURL.appendingPathComponent("ui", isDirectory: true).standardizedFileURL

    override init() {
        super.init()
        let c = WKWebViewConfiguration()
        c.allowsInlineMediaPlayback = true
        c.mediaTypesRequiringUserActionForPlayback = [] // the sounds of calls and messages
        c.allowsPictureInPictureMediaPlayback = false
        c.dataDetectorTypes = []
        c.websiteDataStore = .default()
        #if DEBUG
        c.preferences.setValue(true, forKey: "mockCaptureDevicesEnabled") // the simulator has no camera
        #endif
        c.userContentController.add(Weak(self), name: "vholta")
        c.setURLSchemeHandler(self, forURLScheme: Self.scheme)
        web = Web(frame: .zero, configuration: c) // it keeps a copy: nothing of c counts after this
        web.uiDelegate = self
        web.navigationDelegate = self
        web.isOpaque = false
        web.backgroundColor = Screen.dark
        web.scrollView.backgroundColor = Screen.dark
        web.scrollView.bounces = false
        web.scrollView.contentInsetAdjustmentBehavior = .never
        web.allowsLinkPreview = false
        #if DEBUG
        web.isInspectable = true
        #endif
        load()
    }

    private func load() {
        ready = false
        let c = web.configuration.userContentController
        c.removeAllUserScripts()
        c.addUserScript(WKUserScript(source: shim(), injectionTime: .atDocumentStart, forMainFrameOnly: true))
        #if DEBUG
        c.addUserScript(WKUserScript(source: Script.ears, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        #endif
        web.load(URLRequest(url: Self.home))
    }

    /// The object that ui/src/phone.ts expects.
    private func shim() -> String {
        """
        (() => {
          const post = (op, rest) => webkit.messageHandlers.vholta.postMessage({ op, ...rest });
          const can = \(Self.json(can));
          window.VholtaPhone = Object.freeze({
            system: 'ios', can,
            call: (id, name, args) => post('call', { id, name, args }),
            send: (id, path, body) => post('send', { id, path, body }),
            scan: (id, prefix, text, cancel, other) => post('scan', { id, prefix, text, cancel, other }),
            ready: () => post('ready'),
            bars: (color, light) => post('bars', { color, light }),
            calling: (on) => post('calling', { on }),
            badge: (count) => post('badge', { count }),
            allow: (what) => post('allow', { what }),
            allowed: (what) => !!can[what],
            share: (text) => post('share', { text }),
          });
        })();
        """
    }

    static func json(_ v: Any) -> String {
        (try? JSONSerialization.data(withJSONObject: v, options: .fragmentsAllowed)).map { String(decoding: $0, as: UTF8.self) } ?? "null"
    }

    private func js(_ code: String) {
        DispatchQueue.main.async { if self.ready { self.web.evaluateJavaScript(code, completionHandler: nil) } }
    }

    func events(_ batch: String) { js("__vholta.events(\(batch))") }

    func openNotice(_ tag: String) {
        if ready { Engine.tell("open", tag) }
        else { pendingOpen = tag }
    }

    // CallKit actions have to be acknowledged only after the page joins the call.
    func callAction(_ action: String, space: String, done: @escaping (Bool) -> Void = { _ in }) {
        guard ready else { done(false); return }
        web.callAsyncJavaScript("return await window.__vholta.systemCall(action, space)",
                                arguments: ["action": action, "space": space], in: nil, in: .page) { result in
            guard case .success(let value) = result else { done(false); return }
            done(value as? Bool == true)
        }
    }

    /// Tells the page whether somebody can see it.
    func seen(_ on: Bool) {
        onScreen = on
        js("__vholta.seen(\(on))")
    }

    func allowed(_ what: String, _ yes: Bool) {
        guard can[what] != yes else { return }
        can[what] = yes
        js("VholtaPhone.can[\(Self.json(what))] = \(yes); dispatchEvent(new Event('focus'))")
    }

    func tellBluetooth() {
        DispatchQueue.main.async { self.allowed("bluetooth", Radio.allowed) }
    }

    private func done(_ id: Int, _ result: Result<String, Error>) {
        switch result {
        case .success(let value): js("__vholta.done(\(id),true,\(value))")
        case .failure(let e): js("__vholta.done(\(id),false,\(Self.json(e.localizedDescription)))")
        }
    }
}

/// Without it the page would hold itself forever.
private final class Weak: NSObject, WKScriptMessageHandler {
    private weak var page: Page?
    init(_ p: Page) { page = p }
    func userContentController(_: WKUserContentController, didReceive m: WKScriptMessage) { page?.heard(m) }
}

// What the page asks for

extension Page {
    fileprivate func heard(_ m: WKScriptMessage) {
        guard m.frameInfo.isMainFrame, m.frameInfo.securityOrigin.protocol == Self.scheme, let b = m.body as? [String: Any], let op = b["op"] as? String else { return }
        let id = b["id"] as? Int ?? 0
        switch op {
        case "call":
            let ask = Data("\(b["name"] as? String ?? "")\n\(b["args"] as? String ?? "[]")".utf8)
            Engine.later { self.done(id, Result { String(decoding: try Engine.ask("call", ask), as: UTF8.self) }) }
        case "send": // a piece of a file: a page cannot give the content of a request to its own app
            let path = b["path"] as? String ?? "", body = Data(base64Encoded: b["body"] as? String ?? "") ?? Data()
            Engine.later {
                self.done(id, Result {
                    let a = try Answer(method: "POST", url: path, range: nil, body: body)
                    let text = String(decoding: a.file.readDataToEndOfFile(), as: UTF8.self)
                    guard a.status == 200 else { throw Failed(text) }
                    return Self.json(text)
                })
            }
        case "scan":
            guard let screen = Host.shared.screen, let prefix = b["prefix"] as? String,
                  ["vholta:f.", "vholta:d.", "vholta:v."].contains(prefix),
                  let text = b["text"] as? String, let cancel = b["cancel"] as? String,
                  let other = b["other"] as? String else {
                done(id, .failure(Failed("camera")))
                return
            }
            screen.scan(prefix: prefix, text: text, cancel: cancel, other: other) { [weak self] result in
                self?.done(id, result.map { Self.json($0) })
            }
        case "ready":
            ready = true
            seen(onScreen)
            if let tag = pendingOpen {
                pendingOpen = nil
                openNotice(tag)
            }
            #if DEBUG
            Script.run(on: web)
            #endif
        case "bars":
            Host.shared.screen?.bars(b["color"] as? String ?? "", light: b["light"] as? Bool ?? false)
        case "calling":
            let on = b["on"] as? Bool ?? false
            UIApplication.shared.isIdleTimerDisabled = on
            SystemCalls.shared.calling(on)
        case "badge": Notices.badge(b["count"] as? Int ?? 0)
        case "allow":
            switch b["what"] as? String {
            case "bluetooth": Host.shared.radio.ask()
            case "notices": Notices.shared.ask()
            case "noticeSettings":
                if let url = URL(string: UIApplication.openNotificationSettingsURLString) {
                    UIApplication.shared.open(url)
                }
            default: break
            }
        case "share": Host.shared.screen?.share(b["text"] as? String ?? "")
        #if DEBUG
        case "testNotices":
            guard ProcessInfo.processInfo.environment["VHOLTA_TEST"] != nil else { return }
            Notices.deliveredForTest { self.done(id, .success($0)) }
        case "log": Script.log(b["text"] as? String ?? "")
        #endif
        default: break
        }
    }
}

/// Pictures and files that the engine decrypts on the way.
private struct Answer: Decodable {
    let status: Int, head: [String: String], fd: Int32
    var file: FileHandle { FileHandle(fileDescriptor: fd, closeOnDealloc: true) }

    init(method: String, url: String, range: String?, body: Data = Data()) throws {
        var ask = ["method": method, "url": url]
        ask["range"] = range
        self = try JSONDecoder().decode(Answer.self, from: Engine.ask("web", JSONSerialization.data(withJSONObject: ask) + Data("\n".utf8) + body))
    }
}

extension Page: WKURLSchemeHandler {
    func webView(_: WKWebView, start task: WKURLSchemeTask) {
        let me = ObjectIdentifier(task)
        live.insert(me)
        guard let url = task.request.url, let parts = URLComponents(url: url, resolvingAgainstBaseURL: false), url.host == "app" else { return end(task, me, Failed("bad_url")) }
        let range = task.request.value(forHTTPHeaderField: "Range")
        Engine.later {
            do {
                if parts.path.hasPrefix("/x/") {
                    let a = try Answer(method: "GET", url: parts.percentEncodedPath + (parts.percentEncodedQuery.map { "?" + $0 } ?? ""), range: range)
                    try self.pass(a.file, to: task, me, HTTPURLResponse(url: url, statusCode: a.status, httpVersion: "HTTP/1.1", headerFields: a.head)!)
                } else {
                    try self.give(parts.path, url, range, task, me)
                }
                self.end(task, me, nil)
            } catch {
                self.end(task, me, error)
            }
        }
    }

    func webView(_: WKWebView, stop task: WKURLSchemeTask) { live.remove(ObjectIdentifier(task)) }

    /// A task that was stopped must not hear from us again, and it is stopped on the main thread.
    private func still(_ me: ObjectIdentifier, _ then: () -> Void) throws {
        try onMain {
            guard live.contains(me) else { throw Failed("stopped") }
            then()
        }
    }

    private func end(_ task: WKURLSchemeTask, _ me: ObjectIdentifier, _ e: Error?) {
        onMain {
            guard live.remove(me) != nil else { return }
            if let e { task.didFailWithError(e) } else { task.didFinish() }
        }
    }

    private func pass(_ from: FileHandle, to task: WKURLSchemeTask, _ me: ObjectIdentifier, _ head: URLResponse) throws {
        try still(me) { task.didReceive(head) }
        while let piece = try from.read(upToCount: 256 << 10), !piece.isEmpty { try still(me) { task.didReceive(piece) } }
    }

    /// The files of the interface, which come inside the app.
    private func give(_ path: String, _ url: URL, _ range: String?, _ task: WKURLSchemeTask, _ me: ObjectIdentifier) throws {
        let file = ui.appendingPathComponent(path).standardizedFileURL
        var head = ["Cache-Control": "no-store", "Content-Type": Self.types[file.pathExtension] ?? "application/octet-stream", "Accept-Ranges": "bytes"]
        guard file.path.hasPrefix(ui.path + "/"), let all = try? Data(contentsOf: file, options: .mappedIfSafe) else {
            return try still(me) { task.didReceive(HTTPURLResponse(url: url, statusCode: 404, httpVersion: "HTTP/1.1", headerFields: ["Content-Length": "0"])!) }
        }
        var piece = all, status = 200
        if let range, range.hasPrefix("bytes="), !range.contains(",") {
            let ends = range.dropFirst(6).split(separator: "-", omittingEmptySubsequences: false).map { Int($0) }
            if ends.count == 2, let from = ends[0] ?? ends[1].map({ max(0, all.count - $0) }), from < all.count {
                let to = min(all.count - 1, ends[0] == nil ? all.count - 1 : ends[1] ?? all.count - 1)
                if from <= to {
                    piece = all.subdata(in: from..<to + 1)
                    status = 206
                    head["Content-Range"] = "bytes \(from)-\(to)/\(all.count)"
                }
            }
        }
        head["Content-Length"] = String(piece.count)
        try still(me) {
            task.didReceive(HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: head)!)
            task.didReceive(piece)
        }
    }
}

extension Page: WKUIDelegate, WKNavigationDelegate {
    /// iOS has already asked the person; this is only the second question, the one of the browser.
    func webView(_: WKWebView, requestMediaCapturePermissionFor origin: WKSecurityOrigin, initiatedByFrame f: WKFrameInfo, type _: WKMediaCaptureType, decisionHandler: @escaping (WKPermissionDecision) -> Void) {
        decisionHandler(origin.protocol == Self.scheme && f.isMainFrame ? .grant : .deny)
    }

    /// Nothing but our page is ever loaded here.
    func webView(_: WKWebView, decidePolicyFor a: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        let u = a.request.url
        decisionHandler(u?.scheme == Self.scheme && u?.host == "app" && u?.path == Self.home.path ? .allow : .cancel)
    }

    func webView(_: WKWebView, createWebViewWith _: WKWebViewConfiguration, for _: WKNavigationAction, windowFeatures _: WKWindowFeatures) -> WKWebView? { nil }

    /// iOS wanted its memory back.
    func webViewWebContentProcessDidTerminate(_: WKWebView) {
        #if DEBUG
        Script.log("the page was closed by the system")
        #endif
        load()
    }

    #if DEBUG
    func webView(_: WKWebView, didFailProvisionalNavigation _: WKNavigation!, withError e: Error) { Script.log("the page did not load: \(e)") }
    func webView(_: WKWebView, didFail _: WKNavigation!, withError e: Error) { Script.log("the page stopped loading: \(e)") }
    #endif
}
