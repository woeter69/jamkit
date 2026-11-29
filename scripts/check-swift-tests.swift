import Foundation

#if canImport(FoundationXML)
    import FoundationXML
#endif

// SwiftPM can return success after a parallel XCTest process aborts. Validate
// the retained report independently, including an explicit minimum case count.
final class TestReport: NSObject, XMLParserDelegate {
    var cases = 0
    var invalid = false
    var depth = 0
    var complete = false
    func parser(
        _ parser: XMLParser, didStartElement name: String, namespaceURI: String?,
        qualifiedName: String?, attributes: [String: String]
    ) {
        if depth == 0, !["testsuites", "testsuite"].contains(name) { invalid = true }
        depth += 1
        if name == "testcase" { cases += 1 }
        if ["failure", "error", "skipped"].contains(name) { invalid = true }
        if name == "testsuite" || name == "testsuites" {
            for key in ["failures", "errors", "skipped"] {
                if let value = attributes[key], Int(value) != 0 { invalid = true }
            }
        }
    }
    func parser(
        _ parser: XMLParser, didEndElement name: String, namespaceURI: String?, qualifiedName: String?
    ) {
        depth -= 1
        if depth == 0 { complete = true }
    }
}

guard CommandLine.arguments.count == 3,
    let minimum = Int(CommandLine.arguments[2]), minimum > 0,
    let parser = XMLParser(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
else {
    FileHandle.standardError.write(Data("Usage: swift check-swift-tests.swift REPORT MINIMUM_CASES\n".utf8))
    exit(1)
}
let report = TestReport()
parser.delegate = report
guard parser.parse(), report.complete, report.depth == 0, !report.invalid, report.cases >= minimum else {
    FileHandle.standardError.write(
        Data("XCTest report rejected: \(report.cases) cases; failure, skip, truncation or missing coverage\n".utf8))
    exit(1)
}
print("Validated \(report.cases) XCTest cases without failures, errors or skips")
