import tempfile
import unittest
from pathlib import Path

from check_docs import (
    check_code_maps,
    check_doc_budgets,
    check_impact,
    check_links,
    check_workflows,
)


class DocumentationGateTest(unittest.TestCase):
    def test_vendored_rustdoc_symbols_do_not_hide_missing_local_links(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            readme = root / 'desktop/vendor/glib/README.md'
            readme.parent.mkdir(parents=True)
            readme.write_text('[type](struct@Variant)\n[missing](missing.md)', encoding='utf-8')
            errors = check_links(root, ['desktop/vendor/glib/README.md'])
            self.assertEqual(len(errors), 1)
            self.assertIn('missing.md', errors[0])

    def test_workflow_requires_sha_and_readonly_baseline(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            directory = root / '.github/workflows'
            directory.mkdir(parents=True)
            workflow = directory / 'test.yml'
            workflow.write_text('jobs:\n  job:\n    steps:\n      - uses: actions/checkout@v5\n', encoding='utf-8')
            self.assertEqual(len(check_workflows(root)), 2)
            workflow.write_text('permissions:\n  contents: read\njobs:\n  job:\n    steps:\n      - uses: actions/checkout@' + 'a' * 40 + '\n', encoding='utf-8')
            self.assertEqual(check_workflows(root), [])

    def test_missing_file_and_heading_are_reported(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / 'a.md').write_text('[missing](missing.md)\n[bad](b.md#missing)\n[good](b.md#有效章节)', encoding='utf-8')
            (root / 'b.md').write_text('# 有效章节\n', encoding='utf-8')
            self.assertEqual(len(check_links(root, ['a.md'])), 2)

    def test_changelog_alone_does_not_satisfy_business_sync(self):
        _, errors = check_impact(['server/internal/stats/aggregate.go', 'docs/CHANGELOG.md'], '')
        self.assertTrue(errors)

    def test_real_no_impact_explanation_allows_internal_refactor(self):
        body = '文档影响：无；原因：只调整内部变量命名，输入输出与既有业务语义不变。'
        _, errors = check_impact(['server/internal/stats/aggregate.go'], body)
        self.assertFalse(errors)

    def test_actual_topic_update_satisfies_impact(self):
        _, errors = check_impact(['server/internal/stats/aggregate.go', 'docs/domain/statistics.md'], '')
        self.assertFalse(errors)

    def test_code_maps_expand_braces_and_catch_missing_paths(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / 'server/internal/httpapi').mkdir(parents=True)
            (root / 'server/internal/httpapi/a.go').write_text('package httpapi\n', encoding='utf-8')
            (root / 'docs/api').mkdir(parents=True)
            doc = root / 'docs/api/demo.md'
            doc.write_text(
                '> **代码落点**：`server/internal/httpapi/{a,missing}.go`\n',
                encoding='utf-8',
            )
            errors = check_code_maps(root, ['docs/api/demo.md'])
            self.assertEqual(len(errors), 1)
            self.assertIn('server/internal/httpapi/missing.go', errors[0])

    def test_code_map_table_checks_relative_paths_and_ignores_history(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / 'web/src/pages').mkdir(parents=True)
            (root / 'web/src/pages/HomePage.tsx').write_text('', encoding='utf-8')
            (root / 'web/README.md').write_text(
                '## 1. 代码地图\n\n| 页面 | 文件 |\n|---|---|\n| 首页 | `pages/HomePage.tsx`、`pages/Gone.tsx` |\n',
                encoding='utf-8',
            )
            (root / 'docs/history').mkdir(parents=True)
            (root / 'docs/history/old.md').write_text(
                '> **代码落点**：`server/internal/deleted/x.go`\n',
                encoding='utf-8',
            )
            errors = check_code_maps(root, ['web/README.md', 'docs/history/old.md'])
            self.assertEqual(len(errors), 1)
            self.assertIn('pages/Gone.tsx', errors[0])

    def test_doc_budgets_warn_only_when_exceeding_threshold(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / 'docs').mkdir(parents=True)
            handover = root / 'docs/HANDOVER.md'
            handover.write_text('x' * 1024, encoding='utf-8')
            self.assertEqual(check_doc_budgets(root, ['docs/HANDOVER.md']), [])
            handover.write_text('x' * (17 * 1024), encoding='utf-8')
            warnings = check_doc_budgets(root, ['docs/HANDOVER.md'])
            self.assertEqual(len(warnings), 1)
            self.assertIn('docs/HANDOVER.md', warnings[0])


if __name__ == '__main__':
    unittest.main()
