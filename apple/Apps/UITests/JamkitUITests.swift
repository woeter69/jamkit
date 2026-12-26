import XCTest

final class JamkitUITests: XCTestCase {
    override func setUpWithError() throws { continueAfterFailure = false }
    @MainActor private func launch(reset: Bool = false) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["--ui-testing"] + (reset ? ["--reset-audio"] : [])
        app.launch()
        return app
    }
    @MainActor private func capture(_ app: XCUIApplication, _ name: String) {
        let image = XCTAttachment(screenshot: app.screenshot())
        image.name = name
        image.lifetime = .keepAlways
        add(image)
    }
    @MainActor private func revealInScrollView(_ element: XCUIElement, in app: XCUIApplication) {
        XCTAssertTrue(element.waitForExistence(timeout: 5))
        for _ in 0..<6 {
            if element.isHittable { break }
            app.scrollViews.firstMatch.swipeUp()
        }
        XCTAssertTrue(element.isHittable, "Control must be reachable before tapping")
    }
    @MainActor private func tapInScrollView(_ element: XCUIElement, in app: XCUIApplication) {
        revealInScrollView(element, in: app)
        element.tap()
    }
    @MainActor private func selectDestination(_ name: String, in app: XCUIApplication) {
        let tabs = app.tabBars.buttons.matching(identifier: name).allElementsBoundByIndex
        let buttons = app.buttons.matching(identifier: name).allElementsBoundByIndex
        let labels = app.staticTexts.matching(identifier: name).allElementsBoundByIndex
        guard let destination = (tabs + buttons + labels).first(where: { $0.isHittable }) else {
            XCTFail("No reachable destination: \(name)")
            return
        }
        destination.tap()
        XCTAssertTrue(app.navigationBars[name].waitForExistence(timeout: 5))
    }
    @MainActor func testLocalPlayerControlsAndNowPlaying() throws {
        let app = launch()
        XCTAssertTrue(app.buttons["home.play"].waitForExistence(timeout: 5))
        capture(app, "home")
        XCUIDevice.shared.press(.home)
        app.activate()
        XCTAssertTrue(app.buttons["home.play"].waitForExistence(timeout: 5))
        let enabled = XCTNSPredicateExpectation(
            predicate: NSPredicate(format: "enabled == true"), object: app.buttons["home.play"])
        XCTAssertEqual(XCTWaiter.wait(for: [enabled], timeout: 5), .completed)
        capture(app, "home-foreground")
        tapInScrollView(app.buttons["home.play"], in: app)
        XCTAssertTrue(app.buttons["mini.play"].waitForExistence(timeout: 5))
        let playing = XCTNSPredicateExpectation(
            predicate: NSPredicate(format: "label == 'Pause'"), object: app.buttons["mini.play"])
        XCTAssertEqual(XCTWaiter.wait(for: [playing], timeout: 5), .completed)
        let started = XCTNSPredicateExpectation(
            predicate: NSPredicate(format: "value == 'Playing on this device'"), object: app.buttons["mini.open"])
        XCTAssertEqual(XCTWaiter.wait(for: [started], timeout: 5), .completed)
        app.buttons["mini.open"].tap()
        XCTAssertTrue(app.sliders["now.seek"].waitForExistence(timeout: 5))
        capture(app, "now-playing")
        revealInScrollView(app.sliders["now.seek"], in: app)
        app.sliders["now.seek"].adjust(toNormalizedSliderPosition: 0.5)
        let position = XCTNSPredicateExpectation(
            predicate: NSPredicate(format: "value BEGINSWITH '0:1'"), object: app.sliders["now.seek"])
        XCTAssertEqual(XCTWaiter.wait(for: [position], timeout: 5), .completed)
        tapInScrollView(app.buttons["now.play"], in: app)
        XCTAssertEqual(app.buttons["now.play"].label, "Play")
        app.buttons["Done"].tap()
        XCTAssertTrue(app.buttons["mini.open"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.buttons["mini.play"].label, "Play")
        app.buttons["Next demo"].tap()
        XCTAssertTrue(app.buttons["Now Playing, Blue hour"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.buttons["mini.play"].label, "Play")
    }
    @MainActor func testSearchAndSavedLibrary() throws {
        let app = launch()
        tapInScrollView(app.buttons["Save Copper lines"].firstMatch, in: app)
        selectDestination("Library", in: app)
        XCTAssertTrue(app.buttons["Play Copper lines"].waitForExistence(timeout: 5))
        selectDestination("Search", in: app)
        let search = app.searchFields.firstMatch
        if !search.waitForExistence(timeout: 2) {
            let searchButton = app.navigationBars["Search"].buttons["Search"]
            XCTAssertTrue(searchButton.waitForExistence(timeout: 5))
            searchButton.tap()
        }
        XCTAssertTrue(search.waitForExistence(timeout: 5))
        search.tap()
        search.typeText("not-a-demo")
        XCTAssertTrue(
            app.staticTexts.containing(NSPredicate(format: "label CONTAINS[c] 'No Results'")).firstMatch
                .waitForExistence(timeout: 5))
        capture(app, "search-empty")
    }
    @MainActor func testExplicitAudioRestartRecoversTheSelection() throws {
        let app = launch(reset: true)
        tapInScrollView(app.buttons["home.play"], in: app)
        XCTAssertTrue(app.buttons["home.audio.restart"].waitForExistence(timeout: 5))
        capture(app, "audio-restart")
        app.buttons["mini.open"].tap()
        XCTAssertTrue(app.sliders["now.seek"].waitForExistence(timeout: 5))
        capture(app, "now-playing-restart")
        tapInScrollView(app.buttons["now.audio.restart"], in: app)
        let pause = app.buttons["now.play"]
        XCTAssertTrue(pause.waitForExistence(timeout: 5))
        let expectation = XCTNSPredicateExpectation(predicate: NSPredicate(format: "label == 'Pause'"), object: pause)
        XCTAssertEqual(XCTWaiter.wait(for: [expectation], timeout: 5), .completed)
    }
}
