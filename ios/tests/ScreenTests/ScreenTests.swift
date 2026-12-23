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

    func test4Link() {
        app.launch()
        sleep(6)
        XCUIDevice.shared.system.open(URL(string: ProcessInfo.processInfo.environment["LINK"] ?? "blockhost://tasks")!)
        sleep(3)
        let allow = XCUIApplication(bundleIdentifier: "com.apple.springboard").buttons["Open"]
        if allow.exists { allow.tap() }
        sleep(4)
        shot("30-link")
        XCTAssertEqual(app.state, .runningForeground, "the app is not open")
    }
}
