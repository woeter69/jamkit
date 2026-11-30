import XCTest

final class JamkitUITests: XCTestCase {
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
    @MainActor func testLocalPlayerControlsAndNowPlaying() throws {
        let app = launch()
        XCTAssertTrue(app.buttons["home.play"].waitForExistence(timeout: 5))
        capture(app, "home")
        app.buttons["home.play"].tap()
        XCTAssertTrue(app.buttons["mini.play"].waitForExistence(timeout: 5))
        let playing = XCTNSPredicateExpectation(
            predicate: NSPredicate(format: "label == 'Pause'"), object: app.buttons["mini.play"])
        XCTAssertEqual(XCTWaiter.wait(for: [playing], timeout: 5), .completed)
        app.buttons["mini.open"].tap()
        XCTAssertTrue(app.sliders["now.seek"].waitForExistence(timeout: 5))
        capture(app, "now-playing")
        app.sliders["now.seek"].adjust(toNormalizedSliderPosition: 0.5)
        app.buttons["now.play"].tap()
        XCTAssertEqual(app.buttons["now.play"].label, "Play")
    }
    @MainActor func testSearchAndSavedLibrary() throws {
        let app = launch()
        app.buttons["Save Copper lines"].firstMatch.tap()
        app.tabBars.buttons["Library"].tap()
        XCTAssertTrue(app.buttons["Play Copper lines"].waitForExistence(timeout: 5))
        app.tabBars.buttons["Search"].tap()
        let search = app.searchFields.firstMatch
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
        app.buttons["home.play"].tap()
        XCTAssertTrue(app.buttons["audio.restart"].waitForExistence(timeout: 5))
        capture(app, "audio-restart")
        app.buttons["audio.restart"].tap()
        let pause = app.buttons["mini.play"]
        XCTAssertTrue(pause.waitForExistence(timeout: 5))
        let expectation = XCTNSPredicateExpectation(predicate: NSPredicate(format: "label == 'Pause'"), object: pause)
        XCTAssertEqual(XCTWaiter.wait(for: [expectation], timeout: 5), .completed)
    }
}
