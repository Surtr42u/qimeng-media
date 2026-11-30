"""Offline regression tests. All writes are confined to TemporaryDirectory fixtures."""
import contextlib
import io
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'scripts'))
import archive_common as common
import archiver
import build_manifest
import merger
import push_staged
import sync_from_phone as reverse
import sync_phone
import package_skill
import zipfile


class Fixture(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='media-skill-test-')
        self.root = Path(self.temp.name).resolve()
        self.output = contextlib.redirect_stdout(io.StringIO())
        self.output.__enter__()

    def tearDown(self):
        self.output.__exit__(None, None, None)
        self.temp.cleanup()

    def write(self, relative, data=b'fixture'):
        path = common.inside(self.root, relative)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        return path

    def state(self, folder='library', **fields):
        path = self.root / folder / common.LEDGER
        common.atomic_json(path, dict(author='synthetic', **fields))
        return path

    def message(self, tid='200', num=1, date='2026-10-19 12:00:00', count=1):
        return (3, f'https://pbs.twimg.com/media/{tid}-{num}?format=jpg&name=orig',
                dict(tweet_id=tid, num=num, count=count, date=date, extension='jpg', content='fixture'))

    def fake_download(self, session, item, directory, delay):
        path = common.unique_path(directory, item['date'].replace(':', '-').replace(' ', '_') + f"_{item['num']}.jpg")
        path.write_bytes(f"{item['tweet_id']}:{item['num']}".encode())
        return path

    def archive(self, messages=(), **kwargs):
        with patch.object(archiver, 'SCRIPT_DIR', self.root / 'scripts'), \
             patch.object(archiver, 'load_rules', return_value={}), \
             patch.object(archiver.gallery_dl.config, 'set'), \
             patch.object(archiver.extractor, 'find', return_value=iter(messages)), \
             patch.object(archiver, 'download_media', side_effect=kwargs.pop('download', self.fake_download)):
            return archiver.archive_author(str(self.root / 'library'), user='synthetic', delay=0, **kwargs)

    def stage(self, filename='2026-10-19_12-00-00_1.jpg', keys=('200:1',)):
        author_stage = self.root / 'stage' / 'Author'
        author_stage.mkdir(parents=True)
        record = dict(filename=filename, status='staged', tweet_id='200', num=1,
                      date='2026-10-19 12:00:00', extension='jpg', content='fixture')
        source = author_stage / filename
        source.write_bytes(b'staged fixture')
        record['sha256'] = common.sha256(source)
        common.atomic_json(author_stage / common.STAGING, dict(
            schema_version=2, author='synthetic', records={k:dict(record) for k in keys},
            latest_scanned_tweet_date=record['date'], latest_scanned_tweet_id='200'))
        registry = self.root / 'registry.json'
        common.atomic_json(registry, {'default_phone_base':'/sdcard/Albums', 'targets':[
            {'name':'Author', 'author_handle':'synthetic', 'local_dir':str(self.root/'library'),
             'media_subfolder':'album', 'phone_rel_path':'Author'}]})
        return author_stage, registry, source

    def push(self, registry, **kwargs):
        return push_staged.push_staged_content(self.root/'stage', registry, **kwargs)


class CommonTests(Fixture):
    def test_copy_never_overwrites(self):
        src=self.write('source.jpg',b'new')
        dst=self.write('dest.jpg',b'old')
        with self.assertRaises(FileExistsError): common.copy_new(src,dst)
        self.assertEqual(dst.read_bytes(),b'old')

    def test_path_escape_rejected(self):
        for rel in ('../outside.jpg', '.', str(self.root)):
            with self.assertRaises(ValueError): common.inside(self.root,rel)

    def test_unique_name_accounts_for_generated_suffixes_and_case(self):
        self.write('names/Name.jpg')
        self.write('names/Name_2.jpg')
        self.assertEqual(common.unique_path(self.root/'names','name.jpg').name,'name_3.jpg')

    def test_corrupt_json_not_silently_replaced(self):
        path=self.write('bad.json',b'{broken')
        with self.assertRaises(json.JSONDecodeError): common.load_json(path)


class ArchiveTests(Fixture):
    def test_stage_does_not_create_formal_directory(self):
        result=self.archive([self.message()],stage_dir=self.root/'stage')
        self.assertTrue(result['staged'])
        self.assertFalse((self.root/'library').exists())

    def test_failed_download_does_not_advance_archived_watermark(self):
        self.state(latest_archived_tweet_date='2026-10-18 00:00:00',latest_tweet_id='100')
        result=self.archive([self.message()],download=RuntimeError('offline'))
        state=common.load_json(self.root/'library'/common.LEDGER)
        self.assertEqual(result['failed'],1)
        self.assertEqual(state['latest_tweet_id'],'100')
        self.assertEqual(state['media_records']['200:1']['status'],'failed')

    def test_failures_retry_even_below_scan_watermark(self):
        record=dict(archiver._item(self.message(tid='100',date='2026-10-17 00:00:00')),status='failed')
        self.state(latest_scanned_tweet_date='2026-10-19 00:00:00',media_records={'100:1':record})
        self.assertEqual(self.archive(incremental=True)['downloaded'],1)

    def test_same_tweet_missing_attachment_downloads(self):
        self.write('library/2026-10-19_12-00-00_1.jpg')
        self.assertEqual(self.archive([self.message(num=2,count=2)])['downloaded'],1)

    def test_same_timestamp_different_tweets_both_download(self):
        result=self.archive([self.message('200'),self.message('201')])
        self.assertEqual(result['downloaded'],2)
        self.assertEqual(len(list(common.media_files(self.root/'library'))),2)

    def test_repost_in_direct_mode_keeps_each_origin_and_one_file(self):
        existing = self.write('library/album/approved.jpg', b'photo')
        def download(session, item, directory, delay):
            path = self.fake_download(session, item, directory, delay)
            path.write_bytes(b'other' if item['num'] == 2 else b'photo')
            return path

        result = self.archive([self.message('21'), self.message('22'), self.message('22', num=2)],
                              download=download)
        state = common.load_json(self.root/'library'/common.LEDGER)
        records = state['media_records']
        self.assertEqual(len(list(common.media_files(self.root/'library'))), 2)
        self.assertEqual(records['21:1']['filename'], 'album/approved.jpg')
        self.assertEqual(records['22:1']['filename'], records['21:1']['filename'])
        self.assertNotEqual(records['22:2']['filename'], records['21:1']['filename'])
        self.assertEqual(existing.read_bytes(), b'photo')
        self.assertEqual(result['reused'], 2)

    def test_reposted_stage_shares_one_review_and_does_not_resurrect_rejection(self):
        stage = self.root/'stage'/'Author'
        def download(session, item, directory, delay):
            path = self.fake_download(session, item, directory, delay)
            path.write_bytes(b'one photo')
            return path

        self.archive([self.message('21'), self.message('22')], stage_dir=stage, download=download)
        (only,) = list(common.media_files(stage))
        records = common.read_stage(stage/common.STAGING)['records']
        self.assertEqual(records['21:1']['filename'], records['22:1']['filename'])
        only.unlink()
        self.archive([self.message('23')], stage_dir=stage, download=download)
        self.assertEqual(list(common.media_files(stage)), [])
        self.assertEqual({r['status'] for r in common.read_stage(stage/common.STAGING)['records'].values()},
                         {'rejected'})

    def test_stage_references_existing_copy_and_push_keeps_both_sources(self):
        stage, registry, source = self.stage()
        self.assertTrue(self.push(registry, sync_phone_device=False))
        self.archive([self.message('205')], stage_dir=stage,
                     download=lambda session, item, directory, delay: self.write_in(directory, b'staged fixture'))
        self.assertEqual(list(common.media_files(stage)), [])
        self.assertNotIn('205:1', common.load_json(self.root/'library'/common.LEDGER)['media_records'])
        self.assertTrue(self.push(registry, sync_phone_device=False))
        state = common.load_json(self.root/'library'/common.LEDGER)
        self.assertEqual(state['media_records']['205:1']['filename'], state['media_records']['200:1']['filename'])
        self.assertEqual(len(list(common.media_files(self.root/'library'))), 1)

    def test_two_staged_origins_keep_both_links_after_push(self):
        stage, registry, source = self.stage()
        self.archive([self.message('201')], stage_dir=stage,
                     download=lambda session, item, directory, delay: self.write_in(directory, source.read_bytes()))
        self.assertEqual(list(common.media_files(stage)), [source])
        self.assertTrue(self.push(registry, sync_phone_device=False))
        names = [r['filename'] for r in common.load_json(self.root/'library'/common.LEDGER)['media_records'].values()]
        self.assertEqual(names, ['album/' + source.name] * 2)
        self.assertFalse(stage.exists())
        notes = (self.root/'library'/common.DESCRIPTION).read_text(encoding='utf-8')
        for tid in ('200', '201'):
            self.assertIn('https://x.com/i/status/' + tid, notes)

    def test_recovers_interrupted_publication_before_another_repost(self):
        stage = self.root/'review'
        msg = self.message('21')
        source = self.write('review/kept.jpg', b'one photo')
        record = dict(archiver._item(msg), status='pending', filename=source.name, sha256=common.sha256(source))
        common.atomic_json(stage/common.STAGING, dict(schema_version=2, records={'21:1': record}))
        result = self.archive([self.message('22')], stage_dir=stage,
                              download=lambda session, item, directory, delay: self.write_in(directory, b'one photo'))
        self.assertEqual(result['reused'], 2)
        self.assertEqual(list(common.media_files(stage)), [source])
        records = common.read_stage(stage/common.STAGING)['records']
        self.assertEqual(records['21:1']['filename'], records['22:1']['filename'])

    @staticmethod
    def write_in(directory, data):
        path = Path(directory)/'example.jpg'
        path.write_bytes(data)
        return path

    def test_pinned_old_post_does_not_stop_newer_post(self):
        self.state(latest_archived_tweet_date='2026-10-18 00:00:00')
        result=self.archive([self.message('100',date='2025-01-01 00:00:00'),self.message()],incremental=True)
        self.assertEqual(result['downloaded'],1)

    def test_strict_min_date_survives_and_blocks_old_media(self):
        self.state(strict_min_date='2026-10-19 12:00:00')
        result=self.archive([self.message()],incremental=False)
        self.assertEqual(result['downloaded'],0)
        self.assertEqual(common.load_json(self.root/'library'/common.LEDGER)['strict_min_date'],'2026-10-19 12:00:00')

    def test_deleted_staged_media_becomes_rejected(self):
        self.archive([self.message()],stage_dir=self.root/'stage')
        for path in common.media_files(self.root/'stage'): path.unlink()
        result=self.archive([self.message()],stage_dir=self.root/'stage')
        self.assertEqual(result['downloaded'],0)
        self.assertEqual(common.read_stage(self.root/'stage'/common.STAGING)['records']['200:1']['status'],'rejected')

    def test_interrupted_extraction_keeps_prior_download_and_incomplete_scan(self):
        def stream():
            yield self.message()
            raise RuntimeError('pagination interrupted')
        with self.assertRaises(RuntimeError): self.archive(stream())
        state=common.load_json(self.root/'library'/common.LEDGER)
        self.assertFalse(state['scan_complete'])
        self.assertEqual(state['media_records']['200:1']['status'],'archived')

    def test_second_run_is_idempotent(self):
        self.archive([self.message()])
        self.assertEqual(self.archive([self.message()])['downloaded'],0)

    def test_rejected_content_is_not_restored_under_new_tweet(self):
        digest=__import__('hashlib').sha256(b'200:1').hexdigest()
        self.state(rejected_hashes=[digest])
        self.assertEqual(self.archive([self.message()])['downloaded'],0)
        self.assertEqual(list(common.media_files(self.root/'library')),[])

    def test_full_default_and_flags_are_consistent(self):
        self.state(latest_archived_tweet_date='2026-10-20 00:00:00')
        self.assertEqual(self.archive([self.message()])['downloaded'],1)

    def test_download_rejects_non_cdn_before_network(self):
        session=Mock()
        with self.assertRaises(ValueError):
            archiver.download_media(session,dict(archiver._item(self.message()),url='https://evil.invalid/a.jpg'),self.root,0)
        session.get.assert_not_called()

    def test_download_checks_tls_and_validates_image(self):
        from PIL import Image
        buf=io.BytesIO()
        Image.new('RGB',(4,4),'red').save(buf,format='PNG')
        data=buf.getvalue()
        response=Mock(status_code=200,headers={'Content-Length':str(len(data))})
        response.iter_content.return_value=[data]
        session=Mock()
        session.get.return_value.__enter__=Mock(return_value=response)
        session.get.return_value.__exit__=Mock(return_value=False)
        item=dict(archiver._item(self.message()),extension='png')
        destination=archiver.download_media(session,item,self.root,0)
        self.assertTrue(destination.is_file())
        self.assertNotIn('verify',session.get.call_args.kwargs)
        self.assertFalse(session.get.call_args.kwargs['allow_redirects'])

    def test_refreshed_cdn_url_recovers_failed_queue_in_same_scan(self):
        old=dict(archiver._item(self.message()),status='failed',url='https://pbs.twimg.com/media/expired')
        self.state(media_records={'200:1':old})
        def download(session,item,directory,delay):
            if item['url'].endswith('expired'): raise RuntimeError('expired')
            return self.fake_download(session,item,directory,delay)
        result=self.archive([self.message()],incremental=False,download=download)
        self.assertEqual(result['downloaded'],1)
        self.assertEqual(result['failed'],0)

    def test_auth_denial_stops_run_and_keeps_retry_record(self):
        with self.assertRaises(archiver.MediaAccessBlocked):
            self.archive([self.message('200'),self.message('201')],
                         download=archiver.MediaAccessBlocked('429'))
        state=common.load_json(self.root/'library'/common.LEDGER)
        self.assertFalse(state['scan_complete'])
        self.assertEqual(list(state['media_records']),['200:1'])
        self.assertEqual(state['media_records']['200:1']['status'],'failed')


class ManifestMergeTests(Fixture):
    def test_rebuild_preserves_authoritative_state(self):
        self.state(strict_min_date='2026-01-01 00:00:00',latest_tweet_id='100',
                   latest_archived_tweet_date='2026-01-02 00:00:00',
                   media_records={'100:1':{'status':'rejected'}})
        self.write('library/作品_角色_服装.jpg')
        result=build_manifest.scan_and_build(self.root/'library')
        self.assertEqual(result['latest_tweet_id'],'100')
        self.assertIn('strict_min_date',result)
        self.assertEqual(result['media_records']['100:1']['status'],'rejected')

    def test_hamming_counts_bits(self):
        self.assertEqual(merger.hamming_dist('0'*64,'f'+'0'*63),4)
        self.assertEqual(merger.hamming_dist('0'*64,'f'*64),256)

    def test_similar_images_retain_both_originals(self):
        from PIL import Image
        local=self.root/'local';local.mkdir()
        twitter=self.root/'twitter';twitter.mkdir()
        Image.new('RGB',(8,8),'white').save(local/'[撤回珍藏]_old.png')
        Image.new('RGB',(8,8),'black').save(twitter/'new.png')
        result=merger.merge_libraries(local,twitter,self.root/'out')
        self.assertEqual(len(result['similarity_candidates']),1)
        digests={common.sha256(p) for p in common.media_files(self.root/'out')}
        self.assertEqual(len(digests),2)
        self.assertTrue((self.root/'out'/'[撤回珍藏]_old.png').exists())

    def test_exact_duplicates_share_verified_output(self):
        self.write('local/a.jpg',b'same')
        self.write('twitter/b.jpg',b'same')
        result=merger.merge_libraries(self.root/'local',self.root/'twitter',self.root/'out')
        self.assertEqual(len({r['output'] for r in result['records']}),1)

    def test_output_overlapping_sources_rejected(self):
        self.write('local/a.jpg')
        self.write('twitter/b.jpg')
        with self.assertRaises(ValueError):
            merger.merge_libraries(self.root/'local',self.root/'twitter',self.root/'local'/'out')

    def test_protected_filename_survives_exact_duplicate(self):
        self.write('local/[撤回珍藏]_a.jpg',b'same')
        self.write('twitter/b.jpg',b'same')
        merger.merge_libraries(self.root/'local',self.root/'twitter',self.root/'out')
        self.assertTrue((self.root/'out'/'[撤回珍藏]_a.jpg').exists())


class PushTests(Fixture):
    def test_confirmed_mapping_and_existing_suffix_do_not_overwrite(self):
        stage,registry,source=self.stage()
        old=self.write('library/album/作品_角色_1.jpg',b'old')
        self.write('library/album/作品_角色_10.jpg',b'old10')
        names=self.root/'names.json'
        common.atomic_json(names,{'200:1':'作品_角色_1.jpg'})
        self.assertTrue(self.push(registry,sync_phone_device=False,names=names))
        self.assertEqual(old.read_bytes(),b'old')
        self.assertTrue((old.parent/'作品_角色_11.jpg').exists())

    def test_phone_failure_keeps_sources_and_retry_does_not_duplicate(self):
        stage,registry,source=self.stage()
        with patch.object(push_staged,'find_adb',return_value='MOCK'), \
             patch.object(push_staged,'sync_author_to_phone',side_effect=RuntimeError('offline')):
            self.assertFalse(self.push(registry))
        self.assertTrue(source.exists())
        self.assertEqual(len(list(common.media_files(self.root/'library'))),1)
        with patch.object(push_staged,'find_adb',return_value='MOCK'), \
             patch.object(push_staged,'sync_author_to_phone',return_value=True):
            self.assertTrue(self.push(registry))
        self.assertFalse(stage.exists())
        self.assertEqual(len(list(common.media_files(self.root/'library'))),1)

    def test_all_rejected_files_are_committed_as_tombstones(self):
        stage,registry,source=self.stage()
        source.unlink()
        self.assertTrue(self.push(registry,sync_phone_device=False))
        state=common.load_json(self.root/'library'/common.LEDGER)
        self.assertEqual(state['media_records']['200:1']['status'],'rejected')
        self.assertFalse(stage.exists())

    def test_byte_identical_legacy_file_is_reused(self):
        stage,registry,source=self.stage()
        self.write('library/album/已有角色图.jpg',source.read_bytes())
        self.assertTrue(self.push(registry,sync_phone_device=False))
        self.assertEqual(len(list(common.media_files(self.root/'library'))),1)

    def test_untracked_files_block_cleanup(self):
        stage,registry,source=self.stage()
        (stage/'untracked.jpg').write_bytes(b'unknown')
        self.assertFalse(self.push(registry,sync_phone_device=False))
        self.assertTrue(source.exists())

    def test_changed_source_blocks_commit(self):
        stage,registry,source=self.stage()
        source.write_bytes(b'changed')
        self.assertFalse(self.push(registry,sync_phone_device=False))
        self.assertTrue(source.exists())

    def test_failed_staging_record_is_retained_for_retry(self):
        stage,registry,source=self.stage()
        meta=common.read_stage(stage/common.STAGING)
        meta['records']['201:1']=dict(archiver._item(self.message('201')),status='failed')
        common.atomic_json(stage/common.STAGING,meta)
        self.assertFalse(self.push(registry,sync_phone_device=False))
        self.assertTrue((stage/common.STAGING).exists())
        self.assertEqual(common.read_stage(stage/common.STAGING)['records']['201:1']['status'],'failed')

    def test_explicit_mapping_cannot_escape_library(self):
        stage,registry,source=self.stage()
        names=self.root/'names.json'
        common.atomic_json(names,{'200:1':'../escape.jpg'})
        self.assertFalse(self.push(registry,sync_phone_device=False,names=names))
        self.assertTrue(source.exists())


class PhoneTests(Fixture):
    def test_adb_failure_raises(self):
        failed=subprocess.CompletedProcess([],1,stdout='',stderr='device offline')
        with patch.object(sync_phone.subprocess,'run',return_value=failed):
            with self.assertRaises(RuntimeError): sync_phone.run_adb('MOCK',['shell','find'])

    def test_device_selection_rejects_offline_and_multiple(self):
        for output in ('List of devices attached\nabc offline\n',
                       'List of devices attached\na device\nb device\n'):
            with patch.object(sync_phone,'run_adb',return_value=output):
                with self.assertRaises(RuntimeError): sync_phone.connected_serial('MOCK')

    def test_incomplete_phone_listing_rejected(self):
        with patch.object(sync_phone,'run_adb',return_value='/sdcard/Album/a.jpg'):
            with self.assertRaises(RuntimeError): sync_phone.snapshot_phone('MOCK','serial','/sdcard/Album')

    def test_failed_phone_listing_preserves_local_files(self):
        local=self.write('library/[撤回珍藏]_old.jpg')
        with patch.object(reverse,'connected_serial',return_value='serial'), \
             patch.object(reverse,'snapshot_phone',side_effect=RuntimeError('offline')):
            with self.assertRaises(RuntimeError):
                reverse.reverse_sync_author('MOCK',self.root/'library','/sdcard/Album',apply=True)
        self.assertTrue(local.exists())

    def test_empty_phone_album_requires_explicit_opt_in(self):
        local=self.write('library/old.jpg')
        with patch.object(reverse,'connected_serial',return_value='serial'), \
             patch.object(reverse,'snapshot_phone',return_value={}):
            with self.assertRaises(RuntimeError):
                reverse.reverse_sync_author('MOCK',self.root/'library','/sdcard/Album',apply=True)
        self.assertTrue(local.exists())

    def test_reverse_preview_does_not_mutate(self):
        old=self.write('library/old.jpg')
        raw={'new.jpg':'/sdcard/Album/new.jpg'}
        with patch.object(reverse,'connected_serial',return_value='serial'), \
             patch.object(reverse,'snapshot_phone',return_value=raw):
            result=reverse.reverse_sync_author('MOCK',self.root/'library','/sdcard/Album')
        self.assertEqual(result['remove_to_quarantine'],['old.jpg'])
        self.assertTrue(old.exists())
        self.assertFalse((old.parent/'.sync_quarantine').exists())

    def test_reverse_apply_quarantines_and_keeps_protected(self):
        old=self.write('library/old.jpg',b'old')
        protected=self.write('library/[撤回珍藏]_special.jpg',b'protected')
        raw={'new.jpg':'/sdcard/Album/new.jpg'}
        def adb(*args,**kwargs):
            command=args[1]
            if 'pull' in command: Path(command[-1]).write_bytes(b'new')
            return ''
        digest=__import__('hashlib').sha256(b'new').hexdigest()
        with patch.object(reverse,'connected_serial',return_value='serial'), \
             patch.object(reverse,'snapshot_phone',return_value=raw), \
             patch.object(reverse,'remote_sha256',return_value=digest), \
             patch.object(reverse,'run_adb',side_effect=adb):
            result=reverse.reverse_sync_author('MOCK',self.root/'library','/sdcard/Album',apply=True)
        self.assertFalse(old.exists())
        self.assertTrue((Path(result['quarantine_dir'])/'old.jpg').exists())
        self.assertTrue(protected.exists())
        self.assertEqual((old.parent/'new.jpg').read_bytes(),b'new')

    def test_phone_copy_failure_never_returns_success(self):
        media=self.write('library/image.jpg')
        with patch.object(sync_phone,'connected_serial',return_value='serial'), \
             patch.object(sync_phone,'_remote_exists',return_value=False), \
             patch.object(sync_phone,'run_adb',side_effect=RuntimeError('push failed')):
            with self.assertRaises(RuntimeError):
                sync_phone.sync_author_to_phone('MOCK',media.parent,files_subset=[media])

    def test_phone_hash_mismatch_fails(self):
        media=self.write('library/image.jpg')
        with patch.object(sync_phone,'connected_serial',return_value='serial'), \
             patch.object(sync_phone,'_remote_exists',return_value=False), \
             patch.object(sync_phone,'run_adb',return_value=''), \
             patch.object(sync_phone,'remote_sha256',return_value='0'*64):
            with self.assertRaises(RuntimeError):
                sync_phone.sync_author_to_phone('MOCK',media.parent,files_subset=[media],do_scan=False)

    def test_phone_filename_conflict_fails_before_push(self):
        media=self.write('library/image.jpg')
        with patch.object(sync_phone,'connected_serial',return_value='serial'), \
             patch.object(sync_phone,'_remote_exists',return_value=True), \
             patch.object(sync_phone,'snapshot_phone',return_value={'image.jpg':'/sdcard/Albums/image.jpg'}), \
             patch.object(sync_phone,'remote_sha256',return_value='0'*64), \
             patch.object(sync_phone,'run_adb') as adb:
            with self.assertRaises(RuntimeError):
                sync_phone.sync_author_to_phone('MOCK',media.parent,files_subset=[media])
            adb.assert_not_called()

    def test_phone_copy_verifies_successful_transfer(self):
        media=self.write('library/image.jpg')
        with patch.object(sync_phone,'connected_serial',return_value='serial'), \
             patch.object(sync_phone,'_remote_exists',return_value=False), \
             patch.object(sync_phone,'run_adb',return_value='') as adb, \
             patch.object(sync_phone,'remote_sha256',return_value=common.sha256(media)):
            self.assertTrue(sync_phone.sync_author_to_phone('MOCK',media.parent,files_subset=[media],do_scan=False))
            self.assertTrue(any('push' in call.args[1] for call in adb.call_args_list))

    def test_album_path_cannot_override_base(self):
        for album in ('/sdcard/elsewhere','../elsewhere'):
            with self.assertRaises(ValueError): sync_phone.author_phone_dir('/sdcard/Albums',album)


class PackageTests(Fixture):
    def test_portable_package_excludes_credentials_and_private_registry(self):
        skill=self.root/'skill'
        for relative in package_skill.FILES:
            self.write('skill/'+relative,b'fixture')
        self.write('skill/cookies.txt',b'SECRET')
        self.write('skill/targets_registry.json',b'PRIVATE')
        output=self.root/'portable.skill'
        with patch.object(package_skill,'ROOT',skill): package_skill.package_skill(output)
        with zipfile.ZipFile(output) as archive:
            self.assertEqual(len(archive.namelist()),len(package_skill.FILES))
            self.assertFalse(any(p.endswith('/cookies.txt') or p.endswith('/targets_registry.json')
                                 for p in archive.namelist()))
        with patch.object(package_skill,'ROOT',skill):
            with self.assertRaises(FileExistsError): package_skill.package_skill(output)


if __name__ == '__main__':
    unittest.main()
