import XCTest

final class ScreenTests: XCTestCase {
    let app = XCUIApplication(bundleIdentifier: "io.github.innovateprogram.blockhost")
    let shots = URL(fileURLWithPath: ProcessInfo.processInfo.environment["SHOTS"] ?? NSTemporaryDirectory())

    override func setUp() {
        continueAfterFailure = true
    }

    func shot(_ name: String) {
        let image = XCUIScreen.main.screenshot()
        try? image.pngRepresentation.write(to: shots.appendingPathComponent(name + ".png"))
    }

    func at(_ x: Double, _ y: Double) -> XCUICoordinate {
        let frame = app.windows.firstMatch.frame
        let fx = x < 0 ? frame.width + x : x
        let fy = y < 0 ? frame.height + y : y
        return app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: fx, dy: fy))
    }

    func tab(_ index: Double) {
        let width = app.windows.firstMatch.frame.width
        at(width / 4 * (index + 0.5), -60).tap()
        sleep(3)
    }

    func type(_ text: String) {
        let board = app.keyboards.firstMatch
        for ch in text {
            var key = board.keys[String(ch)]
            if ch == " " { key = board.keys["space"] }
            if ch == "\n" { board.buttons.matching(NSPredicate(format: "label ==[c] 'return'")).firstMatch.tap(); continue }
            if !key.exists {
                for name in ["numbers", "letters", "more"] where board.keys[name].exists {
                    board.keys[name].tap()
                    if key.exists { break }
                }
            }
            if key.exists { key.tap() }
        }
    }

    func skipKeyboardTour() {
        let go = app.buttons["Continue"]
        if go.waitForExistence(timeout: 2) { go.tap() }
    }

    func test1Connect() {
        app.launch()
        sleep(4)
        shot("01-connect")
        guard app.state == .runningForeground else { return XCTFail("the app closed after opening") }
        let frame = app.windows.firstMatch.frame
        for y in [0.61, 0.58, 0.64, 0.55, 0.67] {
            at(frame.width / 2, frame.height * y).tap()
            if app.keyboards.firstMatch.waitForExistence(timeout: 3) { break }
        }
        skipKeyboardTour()
        shot("02-connect-keyboard")
        XCTAssertTrue(app.keyboards.firstMatch.exists, "the keyboard did not open for the address field")
        type("127.0.0.1:8443\n")
        sleep(4)
        shot("03-trust")
    }

    func test2Screens() {
        app.launch()
        sleep(7)
        shot("10-dashboard")
        guard app.state == .runningForeground else { return XCTFail("the app closed after opening") }
        at(200, 600).press(forDuration: 0.05, thenDragTo: at(200, 200))
        sleep(2)
        shot("11-dashboard-scrolled")
        tab(1)
        shot("12-tasks")
        tab(3)
        shot("13-settings")
        at(200, 650).press(forDuration: 0.05, thenDragTo: at(200, 150))
        sleep(2)
        shot("14-settings-scrolled")
        tab(2)
        shot("15-terminal")
        at(-35, -110).tap()
        sleep(2)
        skipKeyboardTour()
        shot("16-terminal-keyboard")
        XCTAssertTrue(app.keyboards.firstMatch.exists, "the keyboard did not open in the terminal")
        type("touch proof\n")
        sleep(2)
        shot("17-terminal-typed")
        XCUIDevice.shared.press(.home)
        sleep(12)
        app.activate()
        sleep(5)
        shot("18-back-from-background")
    }

    func test3Light() {
        XCUIDevice.shared.appearance = .light
        app.launch()
        sleep(7)
        shot("20-light")
        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        shot("21-landscape")
        XCUIDevice.shared.orientation = .portrait
        XCUIDevice.shared.appearance = .dark
        sleep(2)
        shot("22-switched-to-dark")
        XCTAssertEqual(app.state, .runningForeground, "the app is not open")
    }

    func open(_ link: String) {
        XCUIDevice.shared.system.open(URL(string: link)!)
        let allow = XCUIApplication(bundleIdentifier: "com.apple.springboard").buttons["Open"]
        if allow.waitForExistence(timeout: 3) { allow.tap() }
        sleep(4)
    }

    func appears(_ names: [String]) -> Bool {
        let wanted = NSPredicate(format: "identifier IN %@ OR label IN %@", names, names)
        return app.descendants(matching: .any).matching(wanted).firstMatch.waitForExistence(timeout: 10)
    }

    var host: String { ProcessInfo.processInfo.environment["HOST"] ?? "" }
    var server: String { ProcessInfo.processInfo.environment["SERVER"] ?? "none" }

    func test4Link() {
        app.launch()
        sleep(6)
        open("blockhost://server/\(server)?host=\(host)")
        shot("30-link")
        XCTAssertEqual(app.state, .runningForeground, "the app is not open")
    }

    func test5Files() {
        app.launch()
        sleep(6)
        open("blockhost://server/\(server)/files?host=\(host)")
        shot("40-files")
        at(300, 404).tap()
        XCTAssertTrue(appears(["Cancel", "Recents", "Browse"]), "the file picker did not open")
        shot("41-file-picker")
        app.terminate()
        app.launch()
        sleep(6)
        open("blockhost://server/\(server)/files?host=\(host)")
        at(352, 467).tap()
        sleep(1)
        shot("42-file-buttons")
        at(214, 511).tap()
        XCTAssertTrue(appears(["ActivityListView", "UIActivityContentView", "Save to Files", "Copy"]), "the share sheet did not open")
        shot("43-share-sheet")
        XCTAssertEqual(app.state, .runningForeground, "the app is not open")
    }

    func test6Alerts() {
        app.launch()
        sleep(6)
        tab(3)
        at(346, 344).tap()
        sleep(4)
        shot("50-alerts-on")
        for y in [745.0, 762.0] {
            at(100, y).tap()
            sleep(3)
        }
        shot("51-alerts-tested")
        XCTAssertEqual(app.state, .runningForeground, "the app is not open")
    }
}
