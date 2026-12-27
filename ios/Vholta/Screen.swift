import UIKit
import UniformTypeIdentifiers
import WebKit

/// The screen: it shows the page and opens the dialogs of iOS.
final class Screen: UIViewController {
    static let dark = UIColor(red: 10 / 255, green: 10 / 255, blue: 12 / 255, alpha: 1)

    private var light = false
    private var chosen: Later<[URL]>?

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = Self.dark
        Host.shared.screen = self
        let web: WKWebView = Host.shared.page.web
        web.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(web)
        let safe = view.safeAreaLayoutGuide
        NSLayoutConstraint.activate([
            web.topAnchor.constraint(equalTo: safe.topAnchor),
            web.leadingAnchor.constraint(equalTo: safe.leadingAnchor),
            web.trailingAnchor.constraint(equalTo: safe.trailingAnchor),
            web.bottomAnchor.constraint(equalTo: view.keyboardLayoutGuide.topAnchor), // it ends where the keyboard begins
        ])
    }

    override var preferredStatusBarStyle: UIStatusBarStyle { light ? .darkContent : .lightContent }

    /// What is around the page takes the color of the theme.
    func bars(_ color: String, light: Bool) {
        guard color.count == 7, let n = UInt32(color.dropFirst(), radix: 16) else { return }
        self.light = light
        let c = UIColor(red: CGFloat(n >> 16 & 255) / 255, green: CGFloat(n >> 8 & 255) / 255, blue: CGFloat(n & 255) / 255, alpha: 1)
        view.backgroundColor = c
        Host.shared.page.web.backgroundColor = c
        Host.shared.page.web.scrollView.backgroundColor = c
        overrideUserInterfaceStyle = light ? .light : .dark
        setNeedsStatusBarAppearanceUpdate()
    }

    private var top: UIViewController {
        var v: UIViewController = self
        while let next = v.presentedViewController, !next.isBeingDismissed { v = next }
        return v
    }

    func scan(prefix: String, text: String, cancel: String, other: String, done: @escaping (Result<String, Error>) -> Void) {
        guard presentedViewController == nil, view.window != nil else {
            done(.failure(Failed("camera")))
            return
        }
        let scanner = CodeScanner(prefix: prefix, text: text, cancel: cancel, other: other, done: done)
        scanner.modalPresentationStyle = .fullScreen
        present(scanner, animated: true)
    }

    func share(_ text: String) {
        let a = UIActivityViewController(activityItems: [text], applicationActivities: nil)
        a.popoverPresentationController?.sourceView = view // for the iPad
        a.popoverPresentationController?.sourceRect = CGRect(x: view.bounds.midX, y: view.bounds.midY, width: 1, height: 1)
        top.present(a, animated: true)
    }

    private func ask(_ make: @escaping () -> UIDocumentPickerViewController) throws -> [URL] {
        let l = Later<[URL]>()
        DispatchQueue.main.async {
            self.chosen?.give(.success([]))
            self.chosen = l
            let p = make()
            p.delegate = self
            p.presentationController?.delegate = self
            self.top.present(p, animated: true)
        }
        return try l.wait()
    }

    /// Asks where to put a finished file. The thread waits: it belongs to the engine.
    func save(_ file: URL) throws {
        if try ask({ UIDocumentPickerViewController(forExporting: [file], asCopy: true) }).isEmpty { throw Failed("cancelled") }
    }

    /// Copies the chosen file where the engine can read it. Empty when nothing was chosen.
    func pick(_ to: URL) throws -> String {
        guard let from = try ask({ UIDocumentPickerViewController(forOpeningContentTypes: [.item], asCopy: true) }).first else { return "" }
        let open = from.startAccessingSecurityScopedResource()
        defer {
            if open { from.stopAccessingSecurityScopedResource() }
            try? FileManager.default.removeItem(at: from) // it was a copy for us
        }
        try FileManager.default.copyItem(at: from, to: to)
        return to.path
    }
}

extension Screen: UIDocumentPickerDelegate, UIAdaptivePresentationControllerDelegate {
    private func give(_ list: [URL]) {
        chosen?.give(.success(list))
        chosen = nil
    }
    func documentPicker(_: UIDocumentPickerViewController, didPickDocumentsAt list: [URL]) { give(list) }
    func documentPickerWasCancelled(_: UIDocumentPickerViewController) { give([]) }
    func presentationControllerDidDismiss(_: UIPresentationController) { give([]) }
}
