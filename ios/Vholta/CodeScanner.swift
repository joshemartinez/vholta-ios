import AVFoundation
import UIKit
import VisionKit

/// Keep camera frames in VisionKit. Only the matching QR payload crosses into the page.
final class CodeScanner: UIViewController, DataScannerViewControllerDelegate {
    private let prefix: String
    private let text: String
    private let cancel: String
    private let other: String
    private var done: ((Result<String, Error>) -> Void)?
    private var scanner: DataScannerViewController?
    private let hint = UILabel()

    init(prefix: String, text: String, cancel: String, other: String, done: @escaping (Result<String, Error>) -> Void) {
        self.prefix = prefix
        self.text = text
        self.cancel = cancel
        self.other = other
        self.done = done
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError("CodeScanner is created in code") }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        let close = UIButton(type: .system)
        close.setTitle(cancel, for: .normal)
        close.setTitleColor(.white, for: .normal)
        close.addTarget(self, action: #selector(cancelScan), for: .touchUpInside)
        hint.text = text
        hint.numberOfLines = 0
        hint.textAlignment = .center
        hint.textColor = .white
        let controls = UIStackView(arrangedSubviews: [hint, close])
        controls.axis = .vertical
        controls.spacing = 8
        controls.backgroundColor = UIColor.black.withAlphaComponent(0.72)
        controls.layer.cornerRadius = 14
        controls.isLayoutMarginsRelativeArrangement = true
        controls.layoutMargins = UIEdgeInsets(top: 12, left: 12, bottom: 6, right: 12)
        controls.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(controls)
        let safe = view.safeAreaLayoutGuide
        NSLayoutConstraint.activate([
            controls.leadingAnchor.constraint(equalTo: safe.leadingAnchor, constant: 16),
            controls.trailingAnchor.constraint(equalTo: safe.trailingAnchor, constant: -16),
            controls.bottomAnchor.constraint(equalTo: safe.bottomAnchor, constant: -16),
            close.heightAnchor.constraint(greaterThanOrEqualToConstant: 44),
        ])
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        guard scanner == nil, done != nil else { return }
        guard DataScannerViewController.isSupported else { unavailable(); return }
        if AVCaptureDevice.authorizationStatus(for: .video) == .notDetermined {
            AVCaptureDevice.requestAccess(for: .video) { [weak self] allowed in
                DispatchQueue.main.async {
                    if allowed { self?.start() } else { self?.unavailable() }
                }
            }
        } else {
            start()
        }
    }

    private func start() {
        guard done != nil, scanner == nil else { return }
        guard DataScannerViewController.isAvailable else { unavailable(); return }
        let reader = DataScannerViewController(
            recognizedDataTypes: [.barcode(symbologies: [.qr])],
            qualityLevel: .accurate, recognizesMultipleItems: true,
            isHighFrameRateTrackingEnabled: false, isPinchToZoomEnabled: true,
            isGuidanceEnabled: false, isHighlightingEnabled: true
        )
        scanner = reader
        reader.delegate = self
        addChild(reader)
        reader.view.frame = view.bounds
        reader.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.insertSubview(reader.view, at: 0)
        reader.didMove(toParent: self)
        do { try reader.startScanning() } catch { unavailable() }
    }

    func dataScanner(_ dataScanner: DataScannerViewController, didAdd addedItems: [RecognizedItem], allItems: [RecognizedItem]) {
        read(allItems)
    }

    func dataScanner(_ dataScanner: DataScannerViewController, didUpdate updatedItems: [RecognizedItem], allItems: [RecognizedItem]) {
        read(allItems)
    }

    func dataScanner(_ dataScanner: DataScannerViewController, didRemove removedItems: [RecognizedItem], allItems: [RecognizedItem]) {
        read(allItems)
    }

    private func read(_ items: [RecognizedItem]) {
        for case let .barcode(barcode) in items {
            if let code = barcode.payloadStringValue, code.hasPrefix(prefix) {
                finish(.success(code))
                return
            }
        }
        hint.text = items.isEmpty ? text : other
    }

    func dataScanner(_ dataScanner: DataScannerViewController, becameUnavailableWithError error: DataScannerViewController.ScanningUnavailable) {
        unavailable()
    }

    private func unavailable() { finish(.failure(Failed("camera"))) }
    @objc private func cancelScan() { finish(.success("")) }

    private func finish(_ result: Result<String, Error>) {
        guard let callback = done else { return }
        done = nil
        scanner?.stopScanning()
        dismiss(animated: true) { callback(result) }
    }
}
