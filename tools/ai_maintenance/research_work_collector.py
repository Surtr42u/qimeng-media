"""作品研究（research.work）的纯内存候选/作品来源/证据聚合器。

不合并不同平台 ID，不把弱/中线索写成 confirmed；零网络与文件副作用。
"""
from __future__ import annotations

from .research_work_urls import (
    _clean_text,
    _host,
    _is_aggregate,
    _parse_platform_url,
    _platform_from_host,
    _profile_url,
    _safe_url,
)

MAX_CANDIDATES = 20
MAX_WORK_SOURCES = 20
MAX_EVIDENCE = 40
MAX_EXCLUDED = 20
_STRENGTH_ORDER = {"weak": 1, "medium": 2}


class _Collector:
    def __init__(self) -> None:
        self.evidence: list[dict] = []
        self.candidates: list[dict] = []
        self.work_sources: list[dict] = []
        self.excluded: list[dict] = []
        self.truncated = False
        self._evidence_seen: dict[tuple, str] = {}
        self._candidate_index: dict[str, dict] = {}
        self._work_index: dict[str, dict] = {}
        self._item_seen: dict[str, bool] = {}

    def _mark_truncated(self) -> None:
        self.truncated = True

    def add_evidence(self, *, source: str, kind: str, strength: str,
                     summary: str, url: str = "", platform: str = "",
                     stable_id: str | None = None, note: str = "") -> str:
        strength = "medium" if strength == "medium" else "weak"
        key = (source, kind, url, summary, platform, stable_id)
        if key in self._evidence_seen:
            return self._evidence_seen[key]
        if len(self.evidence) >= MAX_EVIDENCE:
            self._mark_truncated()
            return ""
        evidence_id = "ev-" + str(len(self.evidence) + 1)
        self.evidence.append({
            "evidenceId": evidence_id,
            "source": source,
            "kind": kind,
            "strength": strength,
            "summary": _clean_text(summary, 500),
            "url": _safe_url(url),
            "platform": _clean_text(platform, 64),
            "stableId": stable_id,
            "adopted": True,
            "note": note or "只作候选线索；不得当作 confirmed 或作者确认",
        })
        self._evidence_seen[key] = evidence_id
        return evidence_id

    def _merge_candidate(self, *, platform: str, author_name: str, handle: str,
                         stable_id: str | None, stable_url: str, source: str,
                         evidence_id: str, strength: str, note: str = "") -> None:
        if not evidence_id:
            return
        name = _clean_text(author_name, 200)
        handle = _clean_text(handle, 100)
        platform = _clean_text(platform, 64)
        if stable_id:
            key = platform + "|author|id:" + stable_id
        elif handle:
            key = platform + "|author|handle:" + handle.lower()
        else:
            # 无稳定账号/主页时，同名线索不能互相合并成“同一作者”。
            key = (platform + "|author|name:" + name.lower() + "|" + source
                   + "|obs:" + str(len(self.candidates) + 1))
        existing = self._candidate_index.get(key)
        if existing is not None:
            if evidence_id not in existing["evidenceIds"]:
                existing["evidenceIds"].append(evidence_id)
            if source not in existing["sources"]:
                existing["sources"].append(source)
            if _STRENGTH_ORDER.get(strength, 0) > _STRENGTH_ORDER.get(
                    existing["evidenceLevel"], 0):
                existing["evidenceLevel"] = strength
            if not existing.get("stableId") and stable_id:
                existing["stableId"] = stable_id
                existing["stableUrl"] = stable_url
            if note and note not in existing["notes"]:
                existing["notes"].append(note)
            return
        if len(self.candidates) >= MAX_CANDIDATES:
            self._mark_truncated()
            return
        notes = [
            "来源为 Lens/检索摘要/转载页/水印或同名线索，不能确认作者"
            if strength == "weak" else
            "存在平台稳定 ID/URL，但仍缺原帖/作品页与作者主页互证",
        ]
        if note and note not in notes:
            notes.append(note)
        candidate = {
            "candidateId": "cand-" + str(len(self.candidates) + 1),
            "kind": "author",
            "platform": platform,
            "authorName": name,
            "handle": handle,
            "stableId": stable_id,
            "stableUrl": _safe_url(stable_url),
            "sources": [source],
            "evidenceIds": [evidence_id],
            "evidenceLevel": strength,
            "verification": "unconfirmed",
            "authorConfirmed": False,
            "notes": notes,
        }
        self.candidates.append(candidate)
        self._candidate_index[key] = candidate

    def _merge_work_source(self, *, platform: str, kind: str,
                           stable_id: str | None, url: str, title: str,
                           source: str, evidence_id: str, strength: str,
                           note: str = "") -> None:
        if not evidence_id:
            return
        platform = _clean_text(platform, 64)
        title = _clean_text(title, 300)
        url = _safe_url(url)
        if stable_id:
            key = platform + "|" + kind + "|id:" + stable_id
        elif url:
            key = platform + "|" + kind + "|url:" + url
        else:
            key = platform + "|" + kind + "|title:" + title.lower() + "|" + source
        existing = self._work_index.get(key)
        if existing is not None:
            if evidence_id not in existing["evidenceIds"]:
                existing["evidenceIds"].append(evidence_id)
            if source not in existing["sources"]:
                existing["sources"].append(source)
            if _STRENGTH_ORDER.get(strength, 0) > _STRENGTH_ORDER.get(
                    existing["evidenceLevel"], 0):
                existing["evidenceLevel"] = strength
            if not existing.get("stableId") and stable_id:
                existing["stableId"] = stable_id
                existing["url"] = url
            if note and note not in existing["notes"]:
                existing["notes"].append(note)
            return
        if len(self.work_sources) >= MAX_WORK_SOURCES:
            self._mark_truncated()
            return
        notes = ["作品/帖子来源线索；未取得作者主页互证"]
        if note and note not in notes:
            notes.append(note)
        work = {
            "workSourceId": "work-" + str(len(self.work_sources) + 1),
            "kind": kind,
            "platform": platform,
            "stableId": stable_id,
            "url": url,
            "title": title,
            "sources": [source],
            "evidenceIds": [evidence_id],
            "evidenceLevel": strength,
            "verification": "unconfirmed",
            "notes": notes,
        }
        self.work_sources.append(work)
        self._work_index[key] = work

    def _exclude(self, *, kind: str, source: str, reason: str, url: str = "",
                 domain: str = "", platform: str = "",
                 stable_id: str | None = None) -> None:
        if len(self.excluded) >= MAX_EXCLUDED:
            self._mark_truncated()
            return
        safe_url = _safe_url(url)
        self.excluded.append({
            "kind": kind,
            "platform": _clean_text(platform, 64),
            "stableId": stable_id,
            "url": safe_url,
            "domain": _clean_text(domain, 200) or _host(safe_url),
            "source": source,
            "reason": reason,
        })

    def add_link(self, *, url, title="", domain="", author_name="",
                 source: str, evidence_kind: str) -> None:
        safe = _safe_url(url)
        title = _clean_text(title, 300)
        domain = _clean_text(domain, 200) or _host(safe)
        if not safe:
            self.add_text(title=title, domain=domain, source=source,
                          evidence_kind=evidence_kind)
            return
        if _is_aggregate(safe):
            self._exclude(
                kind="aggregate", source=source, domain=_host(safe),
                reason="搜索/聚合/存档页，不是作者主页或作品原帖")
            return
        parsed = _parse_platform_url(safe)
        canonical = parsed["canonicalUrl"] if parsed else safe
        if parsed and parsed.get("stableId") and parsed.get("kind") in ("author", "work"):
            key = ("stable|" + parsed["platform"] + "|" + parsed["kind"] + "|"
                   + str(parsed["stableId"]))
        elif parsed and parsed.get("kind") == "author" and parsed.get("handle"):
            key = "handle|" + parsed["platform"] + "|" + parsed["handle"].lower()
        else:
            key = "url|" + canonical
        if key in self._item_seen:
            self._exclude(
                kind="duplicate", source=source, url=canonical,
                platform=(parsed or {}).get("platform", ""),
                stable_id=(parsed or {}).get("stableId"),
                reason="同一 URL/平台稳定 ID 的重复条目，未重复计入候选")
            return
        self._item_seen[key] = True
        strength = "medium" if parsed and parsed.get("kind") in ("author", "work") \
            else "weak"
        summary = title or (parsed or {}).get("handle", "") or domain or canonical
        evidence_id = self.add_evidence(
            source=source, kind=evidence_kind, strength=strength,
            summary=summary, url=canonical,
            platform=(parsed or {}).get("platform", _platform_from_host(domain)),
            stable_id=(parsed or {}).get("stableId"),
            note=("平台稳定 ID/URL 线索；仍需原帖/作品页与作者主页互证"
                  if strength == "medium" else
                  "检索摘要/转载/聚合线索；不能确认作者"),
        )
        if not evidence_id:
            return
        if parsed and parsed.get("kind") == "author":
            self._merge_candidate(
                platform=parsed["platform"], author_name=author_name or title,
                handle=parsed.get("handle", ""), stable_id=parsed.get("stableId"),
                stable_url=parsed["canonicalUrl"], source=source,
                evidence_id=evidence_id, strength=strength)
            return
        if parsed and parsed.get("kind") == "work":
            self._merge_work_source(
                platform=parsed["platform"], kind="work",
                stable_id=parsed.get("stableId"), url=parsed["canonicalUrl"],
                title=title, source=source, evidence_id=evidence_id,
                strength=strength)
            handle = parsed.get("handle", "")
            if handle or author_name:
                self._merge_candidate(
                    platform=parsed["platform"], author_name=author_name,
                    handle=handle, stable_id=None,
                    stable_url=_profile_url(parsed["platform"], handle),
                    source=source, evidence_id=evidence_id, strength=strength,
                    note="账号由作品/帖子 URL 推断，未确认是原作者")
            return
        if author_name:
            self._merge_candidate(
                platform=_platform_from_host(domain), author_name=author_name,
                handle="", stable_id=None, stable_url="", source=source,
                evidence_id=evidence_id, strength="weak",
                note="检索摘要中的作者名；未取得平台主页或稳定 ID")
            return
        self._merge_work_source(
            platform=_platform_from_host(domain), kind="unknown",
            stable_id=None, url=canonical, title=title, source=source,
            evidence_id=evidence_id, strength="weak")

    def add_text(self, *, title: str, domain: str, source: str,
                 evidence_kind: str) -> None:
        title = _clean_text(title, 300)
        domain = _clean_text(domain, 200)
        if not title and not domain:
            return
        key = ("text|" + source + "|" + title.lower() + "|" + domain.lower())
        if key in self._item_seen:
            return
        self._item_seen[key] = True
        summary = title + (" / " + domain if domain else "")
        evidence_id = self.add_evidence(
            source=source, kind=evidence_kind, strength="weak",
            summary=summary, platform=_platform_from_host(domain),
            note="Lens 正文启发式文本；不保证是作品真名或作者名")
        if not evidence_id:
            return
        self._merge_work_source(
            platform=_platform_from_host(domain), kind="title-clue",
            stable_id=None, url="", title=title or domain, source=source,
            evidence_id=evidence_id, strength="weak",
            note="只有标题/域名线索，没有稳定作品 ID/URL")

    def add_domain(self, *, domain, source: str) -> None:
        domain = _clean_text(domain, 200)
        if not domain:
            return
        key = ("domain|" + source + "|" + domain.lower())
        if key in self._item_seen:
            return
        self._item_seen[key] = True
        self.add_evidence(
            source=source, kind="visual_domain", strength="weak",
            summary=domain, platform=_platform_from_host(domain),
            note="Lens 正文启发式域名线索；不确认作者或作品归属")

    def add_lens(self, data: dict) -> None:
        links = data.get("links")
        if isinstance(links, list):
            for item in links[:20]:
                if isinstance(item, dict):
                    self.add_link(
                        url=item.get("url"), title=item.get("title", ""),
                        domain=item.get("domain", ""), source="lens.links",
                        evidence_kind="lens_link")
        cites = data.get("cites")
        if isinstance(cites, list):
            for item in cites[:20]:
                if isinstance(item, dict):
                    self.add_link(
                        url=item.get("url"), title=item.get("title", ""),
                        domain=item.get("domain", ""), source="lens.cites",
                        evidence_kind="lens_cite")
        titles = data.get("topTitles")
        if isinstance(titles, list):
            for item in titles[:20]:
                if isinstance(item, dict):
                    self.add_text(
                        title=item.get("title", ""), domain=item.get("domain", ""),
                        source="lens.topTitles", evidence_kind="visual_title")
        domains = data.get("topDomains")
        if isinstance(domains, list):
            for domain in domains[:20]:
                if isinstance(domain, str):
                    self.add_domain(domain=domain, source="lens.topDomains")

    def add_provider_items(self, items: list[dict], provider: str) -> None:
        source = "provider." + provider
        for item in items[:20]:
            title = item.get("title", "")
            url = item.get("url")
            domain = item.get("domain", "")
            author = item.get("author", "")
            if _safe_url(url):
                self.add_link(
                    url=url, title=title, domain=domain, author_name=author,
                    source=source, evidence_kind="search_result")
                continue
            author = _clean_text(author, 200)
            title = _clean_text(title, 300)
            domain = _clean_text(domain, 200)
            if not author and not title and not domain:
                continue
            key = "provider-text|" + source + "|" + author.lower() + "|" \
                + title.lower() + "|" + domain.lower()
            if key in self._item_seen:
                self._exclude(
                    kind="duplicate", source=source,
                    reason="同一检索摘要的重复条目，未重复计入候选")
                continue
            self._item_seen[key] = True
            summary = author or title or domain
            evidence_id = self.add_evidence(
                source=source, kind="provider_author" if author else "search_result",
                strength="weak", summary=summary,
                platform=_platform_from_host(domain),
                note="检索摘要/作者名同现线索；不能确认同名账号就是作者")
            if not evidence_id:
                continue
            if author:
                self._merge_candidate(
                    platform=_platform_from_host(domain), author_name=author,
                    handle="", stable_id=None, stable_url="", source=source,
                    evidence_id=evidence_id, strength="weak",
                    note="仅有检索摘要中的同名账号，未取得平台主页或稳定 ID")
            else:
                self._merge_work_source(
                    platform=_platform_from_host(domain), kind="title-clue",
                    stable_id=None, url="", title=title or domain, source=source,
                    evidence_id=evidence_id, strength="weak")
