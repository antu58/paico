package com.skiff.mobile

import kotlinx.coroutines.*
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

class AppUpdaterTest {
    @get:Rule val temporary = TemporaryFolder()
    private val id = "a".repeat(32)
    private val downloadPath = "/release/v1/public/apps/skiff/artifacts/$id/download"
    private val payload = ByteArray(512 * 1024) { (it % 251).toByte() }
    private fun hash(bytes: ByteArray) = MessageDigest.getInstance("SHA-256").digest(bytes)
        .joinToString("") { "%02x".format(it) }
    private fun client(server: MockWebServer, arch: String = "arm64") =
        AppUpdater(Gateway(server.url("/").toString()), InstalledVersion("1.0", 1), arch)
    private fun artifact(url: String = downloadPath, sha: String = hash(payload)) =
        UpdateArtifact(id, "apk", "any", payload.size.toLong(), sha, url)
    private fun reply(update: Boolean, force: Boolean, latest: String = "null") = MockResponse().setBody(
        """{"current_version":"1.0.0","has_update":$update,"force_update":$force,"latest":$latest}"""
    ).setHeader("Content-Type", "application/json").setHeader("Set-Cookie", "secret=do-not-store")
    private fun latest() = """
        {"release_id":"${"b".repeat(32)}","version":"2.1.0","build_number":8,
        "platform":"android","arch":"any","channel":"stable","published_at":"2026-12-10T00:00:00Z",
        "release_notes":"New release","external_url":"https://example.com/update","artifacts":[
        {"id":"$id","filename":"paico.apk","kind":"apk","arch":"any","size_bytes":${payload.size},
        "sha256":"${hash(payload)}","sha512":"ignored","download_url":"$downloadPath"}]}
    """.trimIndent()

    @Test fun anonymousCheckUpdateCurrentAndRequired() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(reply(true, false, latest()))
            server.enqueue(reply(false, false))
            server.enqueue(reply(true, true, latest()))
            val updater = client(server)
            assertTrue(updater.check().also {
                assertFalse(it.force_update)
                assertEquals("2.1.0", it.latest?.version)
                assertEquals(id, it.latest?.apk("arm64")?.id)
            }.has_update)
            assertFalse(updater.check().has_update)
            assertTrue(updater.check().force_update)
            repeat(3) {
                val request = server.takeRequest(2, TimeUnit.SECONDS)!!
                assertEquals("GET", request.method)
                assertEquals("/release/v1/public/apps/skiff/check", request.requestUrl?.encodedPath)
                assertEquals("android", request.requestUrl?.queryParameter("platform"))
                assertEquals("arm64", request.requestUrl?.queryParameter("arch"))
                assertEquals("stable", request.requestUrl?.queryParameter("channel"))
                assertEquals("1.0.0", request.requestUrl?.queryParameter("current_version"))
                assertEquals("1", request.requestUrl?.queryParameter("current_build"))
                assertNull(request.getHeader("Authorization"))
                assertNull(request.getHeader("Cookie"))
            }
        }
    }

    @Test fun malformedReleaseNeverReachesPresentation() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(reply(true, true, """{"version":"2.1.0","build_number":8,"artifacts":null}"""))
            try { client(server).check(); fail("Incomplete release must be rejected") }
            catch (_: IllegalArgumentException) {}
        }
    }

    @Test fun verifiedStreamAndTamperedFileDeleted() = runBlocking {
        MockWebServer().use { server ->
            val directory = temporary.newFolder("updates")
            val updater = client(server)
            server.enqueue(MockResponse().setBody(Buffer().write(payload)))
            val progress = mutableListOf<Int>()
            // The release service can return its root-relative URL without the gateway prefix.
            val file = updater.download(artifact(downloadPath.removePrefix("/release")), directory, progress::add)
            assertArrayEquals(payload, file.readBytes())
            assertEquals(100, progress.last())
            assertTrue(progress.any { it in 1..99 })
            assertTrue(progress.zipWithNext().all { (a,b) -> a <= b })
            val request = server.takeRequest()
            assertEquals(downloadPath, request.path)
            assertNull(request.getHeader("Authorization"))
            assertNull(request.getHeader("Cookie"))
            assertTrue(file.delete())

            val altered = payload.copyOf().also { it[0] = (it[0] + 1).toByte() }
            server.enqueue(MockResponse().setBody(Buffer().write(altered)))
            try {
                updater.download(artifact(), directory) {}
                fail("Unverified APK must never be returned")
            } catch (_: UpdateIntegrityException) {}
            assertEquals(0, directory.listFiles()?.size)
        }
    }

    @Test fun cancelledStreamDeletesPartialFile() = runBlocking {
        MockWebServer().use { server ->
            val directory = temporary.newFolder("cancel")
            server.enqueue(MockResponse().setBody(Buffer().write(payload)).throttleBody(4096, 50, TimeUnit.MILLISECONDS))
            val first = CompletableDeferred<Unit>()
            val job = launch {
                client(server).download(artifact(), directory) { first.complete(Unit) }
            }
            withTimeout(5_000) { first.await() }
            job.cancelAndJoin()
            withTimeout(5_000) {
                while (directory.listFiles()?.isNotEmpty() == true) delay(20)
            }
            assertEquals(0, directory.listFiles()?.size)
        }
    }

    @Test fun onlyCompatibleSameOriginArtifactNoRedirects() = runBlocking {
        MockWebServer().use { server ->
            val updater = client(server, "x64")
            val directory = temporary.newFolder("rejected")
            val exact = artifact().copy(arch = "x64")
            val generic = artifact()
            val release = UpdateRelease("2.1.0", 8, "", "http://example.com", listOf(generic, exact))
            assertEquals(exact, release.apk("x64"))
            assertEquals(generic, release.apk("arm64"))
            assertNull(release.copy(artifacts = listOf(exact)).apk("arm64"))
            assertNull(release.externalURL)
            assertEquals("https://example.com/update", release.copy(external_url = "https://example.com/update").externalURL)
            for (url in listOf("https://example.com$downloadPath", "/release/v1/public/apps/other/artifacts/$id/download",
                "$downloadPath/../other", "$downloadPath?token=abc")) {
                try { updater.download(artifact(url), directory) {}; fail("Rejected URL expected: $url") }
                catch (_: IllegalArgumentException) {}
            }
            assertEquals(0, server.requestCount)
            server.enqueue(MockResponse().setResponseCode(302).setHeader("Location", server.url("/other")))
            try { updater.download(generic, directory) {}; fail("Redirect must not be followed") }
            catch (_: IOException) {}
            assertEquals(1, server.requestCount)
            assertEquals(0, directory.listFiles()?.size)
        }
    }
}
