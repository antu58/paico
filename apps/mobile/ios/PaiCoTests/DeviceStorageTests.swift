import XCTest
@testable import PaiCo

@MainActor final class DeviceStorageTests: XCTestCase {
    func testDiskInventory() throws {
        func read(_ disks: Any?) throws -> [NodeMetrics.Disk]? {
            var data: [String: Any] = ["disk_used_bytes": 2, "disk_total_bytes": 5]
            data["disks"] = disks
            let metrics = try JSONDecoder().decode(NodeMetrics.self, from: MockProtocol.json(data))
            return metrics.storageDisks
        }
        let a: [String: Any] = ["id": "a", "name": "Data", "used_bytes": 6, "total_bytes": 10, "free_bytes": 4]
        var b = a
        b["id"] = "b"
        b["used_bytes"] = 10
        b["free_bytes"] = 0
        XCTAssertEqual(try read(nil)?.first?.free_bytes, 3)
        XCTAssertEqual(try read(NSNull()), [])
        XCTAssertEqual(try read("invalid"), [])
        XCTAssertEqual(try read([]), [])
        let rows = try XCTUnwrap(read([a, b]))
        XCTAssertEqual(rows.map(\.id), ["a", "b"])
        XCTAssertTrue(rows.allSatisfy(\.hasCapacity))
        XCTAssertEqual(DeviceStorage.names(rows, fallback: "Disk"), ["Data 1", "Data 2"])
        XCTAssertEqual(try read([b])?.map(\.id), ["b"])
        for bad in [nil, -1, 1, Int64.max] as [Int64?] {
            b["free_bytes"] = bad
            XCTAssertEqual(try read([a, b])?.map(\.hasCapacity), [true, false])
        }
        b.merge(["total_bytes": 0, "used_bytes": 0, "free_bytes": 0]) { _, value in value }
        XCTAssertEqual(try read([b])?.first?.hasCapacity, false)
    }

    func testConfirmedReadingDuringUpdates() async throws {
        let hosts = HostExample.connected()
        let node = Node(node_id: "desk", name: "Studio", online: true, engines: [], device_type: "desktop", owned: true)
        let owner = HostExample.account
        func visible() -> Bool { DeviceStorage.canDisplay(node, hosts: hosts, userID: owner.userID) }
        try await hosts.refresh { _ in MockProtocol.json(HostExample.page()) }
        XCTAssertTrue(visible())
        XCTAssertTrue(hosts.receive(try HostExample.event("node.updated"), from: owner))
        XCTAssertNil(hosts.current?.nodes[node.id])
        XCTAssertTrue(visible())
        XCTAssertFalse(DeviceStorage.canDisplay(node, hosts: hosts, userID: "another"))
        try await hosts.refresh { _ in MockProtocol.json(HostExample.page(online: false)) }
        XCTAssertFalse(visible())
        try await hosts.refresh { _ in MockProtocol.json(HostExample.page()) }
        XCTAssertTrue(visible())
        XCTAssertTrue(hosts.receive(try HostExample.event("node.deleted"), from: owner))
        XCTAssertFalse(visible())
        try await hosts.refresh { _ in MockProtocol.json(HostExample.page()) }
        XCTAssertTrue(visible())
        hosts.disconnect()
        XCTAssertTrue(visible())
        XCTAssertNil(hosts.current)
        _ = hosts.receive(.ready, from: owner)
        XCTAssertTrue(visible())
        hosts.reset(nil)
        XCTAssertFalse(visible())
    }

    func testByteLabels() {
        XCTAssertEqual(StorageMeter.size(nil), "—")
        XCTAssertEqual(StorageMeter.size(-1), "—")
        XCTAssertEqual(StorageMeter.size(0), "0 B")
        XCTAssertEqual(StorageMeter.size(1), "1 B")
        XCTAssertEqual(StorageMeter.size(1024), "1 KiB")
        XCTAssertEqual(StorageMeter.size(1024 * 1024), "1 MiB")
        XCTAssertEqual(StorageMeter.size(1 << 30), "1 GiB")
        XCTAssertEqual(StorageMeter.size(1 << 40), "1 TiB")
    }
}
