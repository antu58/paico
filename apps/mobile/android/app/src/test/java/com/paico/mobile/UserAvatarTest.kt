package com.paico.mobile

import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.*
import org.junit.Test
import java.io.File
import java.nio.file.Files
import java.util.concurrent.atomic.AtomicInteger

class UserAvatarTest {
    private val pngMagic = byteArrayOf(0x89.toByte(), 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a)
    private fun fakePng(tag: String): ByteArray =
        pngMagic + tag.toByteArray(Charsets.UTF_8) + ByteArray(32) { (it + tag.length).toByte() }

    @Test fun profileRegionOverridesAndClearing() {
        val profile = UserProfile.from(json("user_id" to "sample", "preferred_locale" to "zh-Hans", "preferred_timezone" to "Asia/Shanghai",
            "default_locale" to "en-US", "default_timezone" to "America/Los_Angeles"))
        assertEquals(Language.zh, profile.language)
        assertEquals("Asia/Shanghai", profile.scheduleZone)
        assertEquals("America/Los_Angeles", profile.copy(preferred_timezone = null).scheduleZone)
        assertEquals(Language.system, profile.copy(preferred_locale = null).language)
    }

    @Test fun profileParsingAndWorkspaceDeltaMerge() {
        val hash = sha256(fakePng("v1").inputStream())
        val fullSnapshot = json(
            "cursor" to "c-1",
            "bots" to emptyList<Any>(),
            "nodes" to emptyList<Any>(),
            "projects" to emptyList<Any>(),
            "groups" to emptyList<Any>(),
            "skills" to emptyList<Any>(),
            "items" to emptyList<Any>(),
            "workers" to emptyList<Any>(),
            "sessions" to emptyList<Any>(),
            "notifications" to emptyList<Any>(),
            "schedules" to emptyList<Any>(),
            "profile" to json(
                "user_id" to "u-1",
                "avatar_url" to "/api/v1/users/u-1/avatar/$hash",
                "avatar_sha256" to hash,
                "avatar_updated_at" to "2026-12-10T10:00:00Z"
            )
        )
        val initial = mergeWorkspace(Workspace(), fullSnapshot, full = true)
        assertNotNull(initial.profile)
        assertEquals("u-1", initial.profile!!.user_id)
        assertEquals(hash, initial.profile!!.avatar_sha256)
        assertEquals("/api/v1/users/u-1/avatar/$hash", initial.profile!!.avatar_url)
        assertTrue(initial.profile!!.hasCustomAvatar)

        // Delta omitting profile preserves current profile.
        val unchanged = mergeWorkspace(initial, json("cursor" to "c-2"))
        assertEquals(initial.profile, unchanged.profile)

        // Delta with cleared null avatar fields clears custom avatar.
        val cleared = mergeWorkspace(
            unchanged,
            json(
                "cursor" to "c-3",
                "profile" to json(
                    "user_id" to "u-1",
                    "avatar_url" to null,
                    "avatar_sha256" to null,
                    "avatar_updated_at" to null
                )
            )
        )
        assertEquals(UserProfile("u-1", null, null, null), cleared.profile)
        assertFalse(cleared.profile!!.hasCustomAvatar)

        // Invalid path or user id fails validation.
        assertFalse(UserProfile("../bad", "/api/v1/users/../bad/avatar/$hash", hash, null).hasCustomAvatar)
        assertFalse(UserProfile("u-1", "https://evil.example/avatar.png", hash, null).hasCustomAvatar)
        assertFalse(UserProfile("u-1", "/api/v1/users/u-2/avatar/$hash", hash, null).hasCustomAvatar)
        assertFalse(UserProfile("u-1", "/api/v1/users/u-1/avatar/not-a-hash", "not-a-hash", null).hasCustomAvatar)
    }

    @Test fun sseProfileUpdatedEventTriggersWorkspaceAndProfileRefresh() {
        val event = WorkspaceEvent("42", "profile.updated", "u-1", json("operation" to "update"), "profile")
        assertTrue(event.invalidatesWorkspace())
        assertTrue(event.refreshesProfile())
        val other = WorkspaceEvent("43", "session.updated", "s-1", json(), "session")
        assertFalse(other.refreshesProfile())
        val resync: WorkspaceEvent? = null
        assertTrue(resync.refreshesProfile())
    }

    @Test fun apiContractSendsBearerAuthAndParsesProfileLifecycle() = runBlocking {
        val server = MockWebServer()
        val png = fakePng("server-avatar")
        val hash = sha256(png.inputStream())
        val avatarPath = "/api/v1/users/u-1/avatar/$hash"
        val profileWithAvatar = json(
            "user_id" to "u-1",
            "avatar_url" to avatarPath,
            "avatar_sha256" to hash,
            "avatar_updated_at" to "2026-12-10T11:00:00Z"
        )
        val clearedProfile = json(
            "user_id" to "u-1",
            "avatar_url" to null,
            "avatar_sha256" to null,
            "avatar_updated_at" to null
        )
        server.start()
        try {
            val gateway = Gateway(server.url("/").toString().trimEnd('/'))
            val memoryStore = object : SessionStore {
                var saved: TokenSession? = TokenSession(
                    token = "bearer-secret-token",
                    email = "owner@skiff.test",
                    expiresAt = System.currentTimeMillis() + 3_600_000,
                    origin = gateway.transport,
                    clientId = gateway.clientId
                )
                override fun read() = saved
                override fun write(session: TokenSession) { saved = session }
                override fun clear() { saved = null }
            }
            val auth = AuthClient(gateway, memoryStore)
            assertNotNull(auth.restore())
            val repo = Repository(auth, "owner@skiff.test")

            // 1. GET /api/v1/me/profile
            server.enqueue(MockResponse().setResponseCode(200).setBody(profileWithAvatar.toString()))
            val fetched = repo.userProfile()
            val getReq = server.takeRequest()
            assertEquals("GET", getReq.method)
            assertEquals("/api/v1/me/profile", getReq.path)
            assertEquals("Bearer bearer-secret-token", getReq.getHeader("Authorization"))
            assertEquals(hash, fetched.avatar_sha256)

            // 2. PUT /api/v1/me/avatar
            server.enqueue(MockResponse().setResponseCode(200).setBody(profileWithAvatar.toString()))
            val uploaded = repo.uploadUserAvatar(png, "image/png")
            val putReq = server.takeRequest()
            assertEquals("PUT", putReq.method)
            assertEquals("/api/v1/me/avatar", putReq.path)
            assertEquals("Bearer bearer-secret-token", putReq.getHeader("Authorization"))
            assertTrue(putReq.getHeader("Content-Type").orEmpty().startsWith("image/png"))
            assertArrayEquals(png, putReq.body.readByteArray())
            assertEquals(avatarPath, uploaded.avatar_url)

            // 3. GET /api/v1/users/{userId}/avatar/{sha256} must include Bearer Authorization
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .addHeader("Content-Type", "image/png")
                    .setBody(Buffer().write(png))
            )
            val content = repo.userAvatarContent("u-1", hash, avatarPath)
            val imgReq = server.takeRequest()
            assertEquals("GET", imgReq.method)
            assertEquals(avatarPath, imgReq.path)
            assertEquals("Bearer bearer-secret-token", imgReq.getHeader("Authorization"))
            assertArrayEquals(png, content)

            // 4. DELETE /api/v1/me/avatar
            server.enqueue(MockResponse().setResponseCode(200).setBody(clearedProfile.toString()))
            val deleted = repo.deleteUserAvatar()
            val delReq = server.takeRequest()
            assertEquals("DELETE", delReq.method)
            assertEquals("/api/v1/me/avatar", delReq.path)
            assertEquals("Bearer bearer-secret-token", delReq.getHeader("Authorization"))
            assertNull(deleted.avatar_url)
            assertNull(deleted.avatar_sha256)

            // 5. Delta sync with refreshProfile requests domains=profile
            server.enqueue(MockResponse().setResponseCode(200).setBody(
                json("cursor" to "c-2", "profile" to clearedProfile).toString()
            ))
            val prev = Workspace(
                account = Account("sub-1", "u-1", "owner@skiff.test"),
                cursor = "c-1",
                profile = uploaded
            )
            val next = repo.load(previous = prev, refreshIdentity = false, refreshProfile = true)
            val deltaReq = server.takeRequest()
            assertTrue(deltaReq.path.orEmpty().contains("/api/v1/workspace/delta?since=c-1"))
            assertTrue(deltaReq.path.orEmpty().contains("domains=profile"))
            assertNull(next.profile?.avatar_sha256)
        } finally {
            server.shutdown()
        }
    }

    @Test fun diskCacheHitsZeroNetworkReplacesOldFingerprintAndClearsOnLogout() = runBlocking {
        val root = Files.createTempDirectory("user-avatar-cache-test").toFile()
        val pngA = fakePng("avatar-alpha")
        val hashA = sha256(pngA.inputStream())
        val pngB = fakePng("avatar-beta")
        val hashB = sha256(pngB.inputStream())
        val pngOtherUser = fakePng("avatar-user2")
        val hashOtherUser = sha256(pngOtherUser.inputStream())
        val fetches = AtomicInteger()
        val payloads = mapOf(
            "/api/v1/users/u-1/avatar/$hashA" to pngA,
            "/api/v1/users/u-1/avatar/$hashB" to pngB,
            "/api/v1/users/u-2/avatar/$hashOtherUser" to pngOtherUser
        )
        val source = object : UserAvatarSource {
            override suspend fun fetch(userId: String, sha256: String, url: String): ByteArray {
                fetches.incrementAndGet()
                delay(15)
                return payloads.getValue(url)
            }
        }
        try {
            val cache = UserAvatarCache(root)
            val urlA = "/api/v1/users/u-1/avatar/$hashA"
            val urlB = "/api/v1/users/u-1/avatar/$hashB"

            // Concurrent loads coalesce to a single network fetch and persist to disk.
            List(6) { async { cache.load("u-1", hashA, urlA, source) } }.awaitAll()
                .forEach { assertArrayEquals(pngA, it) }
            assertEquals(1, fetches.get())
            val fileA = cache.avatarFile("u-1", hashA)
            assertTrue(fileA.isFile)

            // Cold cache instance reads directly from disk with ZERO network requests.
            val coldCache = UserAvatarCache(root)
            assertArrayEquals(pngA, coldCache.load("u-1", hashA, urlA, source))
            assertEquals(1, fetches.get())

            // Replacing avatar fetches new hash and immediately deletes old fingerprint file.
            assertArrayEquals(pngB, cache.load("u-1", hashB, urlB, source))
            assertEquals(2, fetches.get())
            assertFalse("Old fingerprint must be deleted on replacement", fileA.exists())
            assertTrue(cache.avatarFile("u-1", hashB).isFile)

            // Deleting avatar (reconcile to null) removes the user's cached file immediately.
            cache.reconcile("u-1", null)
            assertFalse(cache.avatarFile("u-1", hashB).exists())
            assertFalse(cache.userDir("u-1").exists())

            // Populate two users, then logout/clearAll wipes entire cache directory.
            assertArrayEquals(pngB, cache.load("u-1", hashB, urlB, source))
            assertArrayEquals(pngOtherUser, cache.load("u-2", hashOtherUser, "/api/v1/users/u-2/avatar/$hashOtherUser", source))
            assertEquals(4, fetches.get())
            assertTrue(cache.avatarFile("u-1", hashB).isFile)
            assertTrue(cache.avatarFile("u-2", hashOtherUser).isFile)

            cache.clearAll()
            assertFalse(root.exists())

            // After clearAll, reloading must fetch again (no stale memory hit).
            assertArrayEquals(pngB, cache.load("u-1", hashB, urlB, source))
            assertEquals(5, fetches.get())

            // Path traversal or mismatched digest is rejected without fetching.
            assertNull(cache.load("../escape", hashB, "/api/v1/users/../escape/avatar/$hashB", source))
            assertNull(cache.load("u-1", hashA, urlB, source))
            assertEquals(5, fetches.get())

            // Corrupt disk file is evicted and re-fetched.
            File(cache.userDir("u-1"), "$hashB.png").writeText("corrupted")
            assertArrayEquals(pngB, UserAvatarCache(root).load("u-1", hashB, urlB, source))
            assertEquals(6, fetches.get())
        } finally {
            root.deleteRecursively()
        }
    }

    @Test fun previewEndpointSimulatesAvatarLifecycle() = runBlocking {
        val endpoint = PreviewEndpoint(english = false)
        val repo = Repository(endpoint, "preview@skiff.test")
        val initial = repo.userProfile()
        assertEquals("preview", initial.user_id)
        assertFalse(initial.hasCustomAvatar)

        val png = fakePng("preview-pic")
        val updated = repo.uploadUserAvatar(png, "image/png")
        assertTrue(updated.hasCustomAvatar)
        assertEquals(sha256(png.inputStream()), updated.avatar_sha256)
        assertArrayEquals(png, repo.userAvatarContent("preview", updated.avatar_sha256!!, updated.avatar_url!!))

        val ws = repo.load()
        assertEquals(updated, ws.profile)

        val cleared = repo.deleteUserAvatar()
        assertFalse(cleared.hasCustomAvatar)
        assertNull(cleared.avatar_url)
        assertNull(cleared.avatar_sha256)
    }
}
