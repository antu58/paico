import XCTest
@testable import PaiCo

enum AppFixture {
    static let workspace = "/api/v1/workspace"
    static let origin = "https://paico.example.com"
    static let cloud = (zh: "云电脑", en: "Cloud Computer")
}

extension SeatLoginTests {
    func testStandaloneEntry() throws {
        let state = try app()
        XCTAssertNil(state.seatSubscription)
        XCTAssertTrue(SeatAccess.subscriptionRequests.isEmpty)
        XCTAssertTrue(state.hostExtensions.registered.isEmpty)
        XCTAssertEqual(AppEdition.workspace, AppFixture.workspace)
    }
}
