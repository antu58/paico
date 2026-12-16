import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    func createProject(name: String, description: String, context: String = "", groupID: String? = nil, relations: [MemberRelation] = []) async -> Bool {
        await perform {
            guard !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw SkiffError.invalidInput }
            try await endpoint.createProject(self, name: name, description: description, context: context, groupID: groupID, relations: relations)
            try await reload()
        }
    }
    func createGroup(name: String, description: String, projects: [String], context: String = "", relations: [MemberRelation] = []) async -> Bool {
        await perform {
            guard !projects.isEmpty || !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw SkiffError.invalidInput }
            guard projects.allSatisfy({ id in workspace.projects.contains { $0.id == id && $0.group_id == nil } }) else { throw SkiffError.invalidInput }
            try await endpoint.createGroup(self, name: name, description: description, projects: projects, context: context, relations: relations)
            try await reload()
        }
    }
    func saveGroup(_ group: GroupRecord, baseline: GroupRecord? = nil) async -> Bool {
        await perform {
            guard let old = workspace.groups.first(where: { $0.id == group.id }) else { throw SkiffError.invalidInput }
            let relations = group.members?.filter { $0.direct != false } ?? []
            try await endpoint.saveGroup(self, group: group, baseline: baseline, old: old, relations: relations)
            try await reload()
        }
    }
    func dissolveGroup(_ group: GroupRecord) async -> Bool {
        await perform {
            try await endpoint.dissolveGroup(self, group: group)
            try await reload()
        }
    }
    func saveProject(_ project: Project, baseline: Project? = nil) async -> Bool {
        await perform {
            guard let old = workspace.projects.first(where: { $0.id == project.id }) else { throw SkiffError.invalidInput }
            let relations = project.members ?? []
            try await endpoint.saveProject(self, project: project, baseline: baseline, old: old, relations: relations)
            try await reload()
        }
    }
    func deleteProject(_ project: Project) async -> Bool {
        await perform {
            try await endpoint.deleteProject(self, project: project)
            try await reload()
        }
    }
    // Load the catalog on demand, separately from the workspace so an unavailable
    // recommendation service never prevents access to the personal skill library.
    @discardableResult
    func loadRecommendedSkills() async -> Bool {
        await perform {
            try await endpoint.catalog(self)
            recommendedSkillsLoaded = true
        }
    }
    @discardableResult
    func loadRecommendedSkill(_ id: String) async -> Bool {
        await perform {
            try await endpoint.skillDetail(self, id: id)
        }
    }
    @discardableResult
    func installRecommendedSkill(_ id: String) async -> Bool {
        await perform {
            guard let cached = recommendedSkills.first(where: { $0.id == id }) else { throw SkiffError.invalidInput }
            let item = resolveRecommendedInstallation(cached)
            if item.installed {
                recommendedSkills.upsert(item)
                return
            }
            installingRecommendedSkillID = id
            defer { installingRecommendedSkillID = nil }
            let skill = try await endpoint.installSkill(self, item: item)
            workspace.skills.upsert(skill)
            workspace.skillContent[skill.id] = skill.content ?? item.content ?? ""
            if let index = recommendedSkills.firstIndex(where: { $0.id == id }) {
                recommendedSkills[index].installed = true
                recommendedSkills[index].installedSkillId = skill.id
            }
            // The install response may omit SKILL.md, which is present in the
            // workspace snapshot. Keep the optimistic copy visible while syncing.
            try await reload()
        }
    }
    func mergeRecommendedCatalog(_ catalog: [RecommendedSkill]) {
        recommendedSkills = catalog.map { item in
            var next = resolveRecommendedInstallation(item)
            // The list omits the body; keep a cached detail only for the same
            // server content hash so an open preview stays readable after sync.
            if next.content == nil, let hash = next.contentHash,
               let cached = recommendedSkills.first(where: { $0.id == item.id && $0.contentHash == hash }) {
                next.content = cached.content
            }
            return next
        }
    }
    func resolveRecommendedInstallation(_ item: RecommendedSkill) -> RecommendedSkill {
        var next = item
        if let skill = workspace.skills.first(where: { $0.isPersonal && $0.recommendedSkillID == item.id }) {
            next.installed = true
            next.installedSkillId = skill.id
        } else if !next.installed {
            next.installedSkillId = nil
        }
        return next
    }
    func reconcileRecommendedSkills() {
        let ids = Set(workspace.skills.map(\.id))
        recommendedSkills = recommendedSkills.map { item in
            var next = item
            if let id = next.installedSkillId, !ids.contains(id) {
                next.installed = false
                next.installedSkillId = nil
            }
            return resolveRecommendedInstallation(next)
        }
    }
    func saveSkill(_ skill: Skill, content: String, source: String) async -> Bool {
        await perform {
            let old = workspace.skills.first { $0.id == skill.id }
            guard skill.isPersonal else { throw SkiffError.invalidInput }
            try await endpoint.saveSkill(self, skill: skill, old: old, content: content, source: source)
            try await reload()
        }
    }
    func loadSkillReference(skillID: String, path: String) async throws -> String {
        guard let skill = workspace.skills.first(where: { $0.id == skillID && $0.isPersonal }),
              skill.references?.contains(where: { $0.path == path }) == true else { throw SkiffError.invalidInput }
        return try await endpoint.reference(self, skill: skill, path: path)
    }
    func requestSkillDeletion(_ skill: Skill) {
        guard workspace.skills.contains(where: { $0.id == skill.id }) else { return }
        deleteRequest = .init(skill: skill, references: workspace.references(to: skill.id))
    }
    func confirmSkillDeletion(_ request: SkillDeletion) async {
        deleteRequest = nil
        await perform {
            guard try await endpoint.deleteSkill(self, request: request) else { return }
            workspace.skills.removeAll { $0.id == request.skill.id }
            workspace.skillContent.removeValue(forKey: request.skill.id)
            workspace.hideSystemSkills()
            reconcileRecommendedSkills()
            try await reload()
        }
    }
}
