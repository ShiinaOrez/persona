import { interactionResolution } from './InteractionDecision';
import { util } from '@kit.ArkTS';
import { HubTransport, EndpointConfig, HttpFailure } from '../platform/HubTransport';
import { ResourceRow, Wire, ChatMessage, Decision, DecisionField, SessionLauncher, SessionModelCatalog } from './Wire';

import { LocalStore } from '../platform/LocalStore';
import { MutationStore, MutationRecord } from './MutationStore';

export function segment(value: string): string { return encodeURIComponent(value); }

function completeSessionRow(row: Record<string, Object>): boolean {
  if (!Wire.text(row, 'id') && !Wire.text(row, 'session_id')) return false;
  if (row['undelivered'] === undefined || row['undelivered'] === null) return true;
  return Array.isArray(row['undelivered']) && Wire.rows(row, 'undelivered').every((item: Record<string, Object>) => !!Wire.text(item, 'id'));
}

export class HubRepository {
  readonly transport: HubTransport;
  private owner: string;
  private defaultOwner: string;
  readonly mutations: MutationStore | undefined;
  private changed: () => void;
  private sessionRevision: string = '';
  private sessionSnapshot = new Map<string, ResourceRow>();
  private pagedRead?: Promise<ResourceRow[]>;
  constructor(config: EndpointConfig, local?: LocalStore, changed: () => void = () => {}, defaultOwner: string = config.managerId,
    transport?: HubTransport) {
    this.transport = transport || new HubTransport(config); this.owner = config.managerId; this.changed = changed; this.defaultOwner = defaultOwner;
    if (local) this.mutations = MutationStore.shared(local, JSON.stringify([config.hubId, config.managerId]));
  }
  async call(path: string, method: string = 'GET', body: Record<string, Object> = {}, op: string = '', admit?: () => boolean, completedAsAck: boolean = false,
    acknowledged?: (result: Record<string, Object>) => boolean, emptyRequest: boolean = false,
    messageRequestBytes?: number): Promise<Record<string, Object>> {
    const payload=method==='GET' || emptyRequest && !Object.keys(body).length ? '' : JSON.stringify(body);
    const catalogRead = method === 'GET' && /^\/api\/v1\/machines\/[^/]+\/launchers\/[^/]+\/models(?:\?|$)/.test(path);
    // An earlier transcript page can make the Hub read a long file from the computer; it is prefetched, so waiting is unseen.
    const historyRead = method === 'GET' && /^\/api\/v1\/sessions\/[^?]+\/items\?(?:[^#]*&)?before_seq=/.test(path);
    const timeout = catalogRead ? 75000 : historyRead ? 30000 : method === 'POST' && (path === '/api/v1/sessions' || path.endsWith('/takeover')) ? 110000 : undefined;
    if (method === 'GET' || !this.mutations) {
      if (admit && !admit()) throw new HttpFailure(0, 'request_updated', false);
      const result = Wire.parse(await this.transport.request(path, method, payload, op, messageRequestBytes, timeout));
      if (acknowledged && !acknowledged(result)) throw new HttpFailure(0, 'result_unknown', true);
      return result;
    }
    const record = await this.mutations.begin(path, method, payload, op); this.changed();
    let pendingReceipt = false;
    try {
      if (admit && !admit()) { await this.mutations.finish(record, 'failed'); throw new HttpFailure(0, 'request_updated', false); }
      const result = Wire.parse(await this.transport.request(path, method, payload, record.id, messageRequestBytes, timeout));
      const state = Wire.text(result, 'state');
      if (state === 'pending' || state === 'unknown' || Wire.text(result, 'delivered') === 'unknown') {
        pendingReceipt = state === 'pending'; await this.mutations.finish(record, pendingReceipt ? 'pending' : 'unknown'); throw new HttpFailure(202, 'result_unknown', true, pendingReceipt);
      }
      if (acknowledged && !acknowledged(result)) throw new HttpFailure(0, 'result_unknown', true);
      await this.mutations.finish(record, 'done'); return result;
    } catch (error) {
      if (completedAsAck && record.state === 'done') return Wire.payload(['state'], ['done']);
      if (record.state === 'pending' && !pendingReceipt) await this.mutations.finish(record, error instanceof HttpFailure && error.resultPending ? 'pending' : error instanceof HttpFailure && !error.resultUnknown ? 'failed' : 'unknown');
      if (completedAsAck && record.state === 'done') return Wire.payload(['state'], ['done']);
      if (error instanceof HttpFailure) throw error;
      throw new HttpFailure(0, 'result_unknown', true);
    } finally { this.changed(); }
  }
  async upload(path: string, bytes: ArrayBuffer, admit?: () => boolean, requestLimit?: number): Promise<Record<string, Object>> {
    if (!this.mutations) throw new Error('storage_unavailable');
    const record = await this.mutations.begin(path, 'POST', ''); this.changed();
    try {
      if (admit && !admit()) { await this.mutations.finish(record, 'failed'); throw new HttpFailure(0, 'request_updated', false); }
      const result = await this.transport.requestBytes(path, 'POST', bytes, 'application/octet-stream', record.id, requestLimit);
      const receipt = Wire.parse(util.TextDecoder.create('utf-8', { fatal: true }).decodeToString(new Uint8Array(result.data)));
      if (!Wire.text(receipt, 'path') && !Wire.text(receipt, 'name')) throw new HttpFailure(0, 'result_unknown', true);
      await this.mutations.finish(record, 'done'); return receipt;
    } catch (error) {
      if (record.state === 'pending') await this.mutations.finish(record, error instanceof HttpFailure && error.resultPending ? 'pending' : error instanceof HttpFailure && !error.resultUnknown ? 'failed' : 'unknown');
      if (error instanceof HttpFailure) throw error;
      throw new HttpFailure(0, 'result_unknown', true);
    } finally { this.changed(); }
  }
  async list(path: string, envelope: string, kind: string, merged: boolean = false, observe?: (source: Record<string,Object>) => void): Promise<ResourceRow[]> {
    const result = await this.call(path), rows = Wire.rows(result, envelope);
    // Only a complete session list can establish that a manager-held operation has disappeared.
    if (path === '/api/v1/sessions' && (!Array.isArray(result[envelope]) || Wire.bool(result, 'has_more') ||
      !rows.every(completeSessionRow))) throw new Error('incomplete_sessions');
    if (observe) observe(result);
    return this.resourceRows(rows, kind, merged);
  }

  private resourceRows(rows: Record<string, Object>[], kind: string, merged: boolean): ResourceRow[] {
    return rows.map((item: Record<string, Object>) => this.resourceRow(item, kind, merged))
      .filter((row: ResourceRow) => !merged || row.manager === this.owner);
  }

  private resourceRow(item: Record<string, Object>, kind: string, merged: boolean): ResourceRow {
    const row = ResourceRow.from(item, kind);
    if (!Wire.has(item, 'manager')) row.manager = merged ? this.defaultOwner : this.owner;
    return row;
  }

  get sessionListRevision(): string { return this.sessionRevision; }

  hasSessionRevision(revision: string): boolean { return !!revision && this.sessionRevision === revision; }

  async sessions(paged: boolean = false): Promise<ResourceRow[]> {
    if (!paged) return this.list('/api/v1/sessions', 'sessions', 'session', true);
    if (this.pagedRead) return this.pagedRead;
    const read = this.readSessionPages(this.sessionRevision).catch((error: Error): Promise<ResourceRow[]> => {
      if (error instanceof HttpFailure && error.status === 409 && ['cursor_expired', 'revision_expired'].includes(error.code))
        return this.readSessionPages('');
      throw error;
    });
    this.pagedRead = read;
    try { return await read; } finally { if (this.pagedRead === read) this.pagedRead = undefined; }
  }

  private async readSessionPages(since: string): Promise<ResourceRow[]> {
    // The desktop and held-message views need complete rows, including agents hidden from the list UI.
    // Keep the previous revision intact until every page of this revision has arrived.
    let snapshot = since ? this.sessionSnapshot : new Map<string, ResourceRow>();
    const query = '/api/v1/sessions?summary=0&include_hidden=1&limit=50' + (since ? '&since=' + segment(since) : '');
    const cursors = new Set<string>();
    let cursor = '', revision = '', total = 0;
    do {
      const page = await this.call(query + (cursor ? '&cursor=' + segment(cursor) : ''));
      const nextRevision = Wire.text(page, 'revision');
      const rows = Wire.rows(page, 'sessions');
      const pageTotal = Wire.number(page, 'total', -1);
      if (!nextRevision || !Number.isSafeInteger(pageTotal) || pageTotal < 0 ||
        (revision && (revision !== nextRevision || total !== pageTotal)) || !Array.isArray(page['sessions']) ||
        !rows.every(completeSessionRow)) throw new Error('incomplete_sessions');
      revision = nextRevision;
      total = pageTotal;
      const removed = Wire.strings(page, 'remove');
      if (snapshot === this.sessionSnapshot && (rows.length || removed.length)) snapshot = new Map(snapshot);
      for (const key of removed) {
        const pair = JSON.parse(key) as string[];
        if (!Array.isArray(pair) || pair.length !== 2 || typeof pair[0] !== 'string' || typeof pair[1] !== 'string')
          throw new Error('incomplete_sessions');
        snapshot.delete(JSON.stringify(pair));
      }
      for (const row of rows) {
        const machine = Wire.text(row, 'machine_id'), id = Wire.text(row, 'session_id', Wire.text(row, 'id'));
        if (!machine || !id) throw new Error('incomplete_sessions');
        snapshot.set(JSON.stringify([machine, id]), this.resourceRow(row, 'session', true));
      }
      if (!Wire.bool(page, 'has_more')) break;
      cursor = Wire.text(page, 'next_cursor');
      if (!cursor || cursors.has(cursor)) throw new Error('incomplete_sessions');
      cursors.add(cursor);
    } while (cursor);
    if (snapshot.size !== total) throw new Error('incomplete_sessions');
    this.sessionSnapshot = snapshot;
    this.sessionRevision = revision;
    // Callers may overlay local held messages. The cached server rows stay authoritative.
    return Array.from(snapshot.values()).filter((row: ResourceRow) => row.manager === this.owner).map((row: ResourceRow) => row.copy());
  }
  async machines(): Promise<ResourceRow[]> { return this.list('/api/v1/machines', 'machines', 'machine', true); }
  isDefaultManager(): boolean { return !this.defaultOwner || this.owner === this.defaultOwner; }
  async todos(): Promise<ResourceRow[]> { return this.list('/api/v1/todos', 'todos', 'todo'); }
  async inbox(): Promise<ResourceRow[]> { return this.list('/api/v1/inbox?sources=all', 'items', 'inbox', true); }
  async knowledge(kind: string = 'projects', query: string = ''): Promise<ResourceRow[]> {
    if (!['projects', 'chats', 'people', 'docs', 'meetings', 'events', 'recordings'].includes(kind)) throw new Error('unsupported');
    if (query) {
      const data = await this.call('/api/v1/kb-search?q=' + segment(query) + '&messages=0');
      return Wire.rows(data, 'hits').map((item: Record<string, Object>) => {
        const row = new ResourceRow(Wire.text(item, 'path'), Wire.text(item, 'line'), 'knowledge_hit'); row.detail = Wire.text(item, 'path'); row.manager = this.owner; return row;
      });
    }
    const rows = await this.list('/api/v1/kb/' + kind, 'items', 'knowledge');
    rows.forEach((row: ResourceRow) => row.path = kind); return rows;
  }
  async conversations(): Promise<ResourceRow[]> { return this.list('/api/v1/assistant', 'conversations', 'conversation'); }
  async newConversation(main: boolean, op: string): Promise<ResourceRow> {
    const data = await this.call('/api/v1/assistant/conversations', 'POST', Wire.payload(['main', 'prompt'], [main, '']), op);
    const row = ResourceRow.from(Wire.object(data, 'session'), 'conversation'); row.session = row.id; row.manager = this.owner; return row;
  }
  async resource(row: ResourceRow): Promise<ResourceRow> {
    if (row.kind === 'knowledge_hit') return row;
    const root = row.kind === 'todo' ? '/todos/' : row.kind === 'inbox' ? '/inbox/' : '/kb/' + segment(row.path) + '/';
    const result = await this.call('/api/v1' + root + segment(row.id) + '?manager=' + segment(row.manager));
    const data = Wire.object(result, row.kind === 'todo' ? 'todo' : row.kind === 'knowledge' ? 'detail' : 'item');
    const next = ResourceRow.from(Object.keys(data).length ? data : result, row.kind); next.path = row.path; next.manager = row.manager;
    if (next.id && next.id !== row.id) throw new Error('identity_changed');
    next.id = row.id; return next;
  }
  async save(row: ResourceRow, title: string, content: string, done?: boolean): Promise<void> {
    if (row.kind !== 'todo') throw new Error('unsupported');
    const body = Wire.payload(['title'], [title]);
    body[row.kind === 'todo' ? 'notes' : 'content'] = content;
    if (done !== undefined) body['done'] = done;
    const root = row.kind === 'todo' ? '/todos' : '/knowledge/items';
    await this.call('/api/v1' + root + (row.id ? '/' + segment(row.id) : '') + '?manager=' + segment(row.manager), row.id ? 'PATCH' : 'POST', body);
  }
  async remove(row: ResourceRow): Promise<void> {
    if (row.kind !== 'todo') throw new Error('unsupported');
    const root = '/todos/';
    await this.call('/api/v1' + root + segment(row.id) + '?manager=' + segment(row.manager), 'DELETE');
  }
  async feed(row: ResourceRow): Promise<Record<string, Object>> {
    return this.call('/api/v1/sessions/' + segment(row.machine) + '/' + segment(row.session || row.id) + '/items?lines=80&fold_work=1&lazy_images=1');
  }
  async cards(row: ResourceRow): Promise<Record<string, Object>> { return this.call('/api/v1/assistant/conversations/' + segment(row.id) + '/feed'); }
  async branch(row: ResourceRow, branchId: string, admit?: () => boolean): Promise<Record<string, Object>> {
    const path = '/api/v1/assistant/conversations/' + segment(row.machine) + '/' + segment(row.session || row.id) +
      '/branches/' + segment(branchId) + '?fold_work=1&lazy_images=1';
    return this.call(path, 'GET', {}, '', admit);
  }
  async send(row: ResourceRow, text: string, op: string, context: string, images: Object[] = [], admit?: () => boolean, messageRequestBytes?: number,
    editGroupId: string = '', reuseImagesFromItemId: string = '', clearDraft: string = ''): Promise<Record<string, Object>> {
    const body = Wire.payload(['text', 'client_msg_id'], [text, op]);
    if (images.length) body['images'] = images;
    if (editGroupId) body['edit_group_id'] = editGroupId;
    if (reuseImagesFromItemId) body['reuse_images_from_item_id'] = reuseImagesFromItemId;
    if (clearDraft) body['clear_draft'] = clearDraft;
    return this.call('/api/v1/sessions/' + segment(row.machine) + '/' + segment(row.session || row.id) + '/messages', 'POST', body, op, admit, true, undefined, false, messageRequestBytes);
  }

  async stop(row: ResourceRow, admit?: () => boolean): Promise<void> { await this.call('/api/v1/sessions/' + segment(row.machine) + '/' + segment(row.session || row.id) + '/interrupt', 'POST', {}, '', admit); }
  async decisions(): Promise<Record<string, Object>[]> {
    const result = await this.call('/api/v1/interactions'); return Wire.rows(result, 'interactions');
  }
  async resolve(request: Decision, option: string, values: Record<string, Object>, op: string, admit?: () => boolean): Promise<Record<string, Object>> {
    const body = interactionResolution(request, option, values);
    return this.call('/api/v1/interactions/' + segment(request.id) + '/resolve', 'POST', body, op, admit);
  }
  async saveKnowledge(row: ResourceRow, tags: string[], importance: string): Promise<void> {
    if (row.kind !== 'knowledge' || !row.id || !['projects','chats','people','docs','meetings','events','recordings'].includes(row.path)) throw new Error('unsupported');
    const body = Wire.payload(['tags'], [tags]); if (importance) body['importance'] = importance;
    await this.call('/api/v1/kb/' + segment(row.path) + '/' + segment(row.id) + '?manager=' + segment(row.manager), 'PUT', body);
  }
  async reply(row: ResourceRow, text: string, op: string): Promise<ResourceRow> {
    const target = Wire.object(row.data(), 'reply_target');
    const body = Wire.payload(['text', 'client_id'], [text, op]);
    if (Object.keys(target).length || Wire.has(row.data(), 'mail')) {
      const uid = Wire.number(target, 'uid'), version = Wire.text(target, 'version');
      if (!Number.isInteger(uid) || uid <= 0 || uid > 4294967295 || !version) throw new Error('request_updated');
      body['expected_uid'] = uid; body['expected_version'] = version;
    }
    const result = await this.call('/api/v1/inbox/' + segment(row.id) + '/reply?manager=' + segment(row.manager), 'POST', body, op);
    const item = Wire.object(result, 'item'); const next = ResourceRow.from(Object.keys(item).length ? item : result, 'inbox'); next.manager = row.manager; return next;
  }
  async processInbox(row: ResourceRow): Promise<ResourceRow> {
    const result = await this.call('/api/v1/inbox/' + segment(row.id) + '/done?manager=' + segment(row.manager), 'POST', Wire.payload(['done'], [!row.isDone()]));
    const item = Wire.object(result, 'item'); const next = ResourceRow.from(Object.keys(item).length ? item : result, 'inbox'); next.manager = row.manager; return next;
  }
  async sessionLaunchers(machine: string): Promise<SessionLauncher[]> {
    const result = await this.call('/api/v1/machines/' + segment(machine) + '/launchers');
    return SessionLauncher.choices(Wire.rows(result, 'launchers'));
  }
  async sessionModels(machine: string, launcher: string, refresh: boolean): Promise<SessionModelCatalog> {
    const path = '/api/v1/machines/' + segment(machine) + '/launchers/' + segment(launcher) + '/models';
    return new SessionModelCatalog(await this.call(path + (refresh ? '?refresh=1' : '')));
  }
  async createAgent(prompt: string, machine: ResourceRow, cwd: string, launcher: string, op: string, todoId: string = '', admit?: () => boolean, workspaceId: string = '', host: string = '', model: string = '', effort: string = '', tabName: string = '', agent: string = ''): Promise<ResourceRow> {
    if (!machine.id || machine.manager && machine.manager !== this.owner || Wire.text(machine.data(), 'trust') === 'pending' ||
      !Wire.bool(machine.data(), 'online', true) || Wire.bool(machine.data(), 'pending_confirm') || Wire.bool(machine.data(), 'pending')) throw new Error('permission_denied');
    const body = Wire.payload(['machine_id', 'cwd', 'launcher', 'prompt'], [machine.id, cwd, launcher, prompt]);
    if (launcher && agent) body['agent_type'] = agent;
    if (model) body['model'] = model;
    if (effort) body['effort'] = effort;
    const name = tabName.trim();
    if (name) body['tab_name'] = name;
    if (workspaceId && host) { body['workspace_id'] = workspaceId; body['host'] = host; }
    if (todoId) body['todo_id'] = todoId;
    const result = await this.call('/api/v1/sessions', 'POST', body, op, admit, false, (reply: Record<string,Object>): boolean => {
      const session = Wire.object(reply,'session');
      return !!Wire.text(session,'session_id',Wire.text(session,'id')) && Wire.text(session,'machine_id',machine.id) === machine.id;
    });
    const row = ResourceRow.from(Wire.object(result, 'session'), 'session'); row.manager = this.owner; row.machine = row.machine || machine.id; row.session = row.session || row.id; return row;
  }
  close(): void { this.transport.close(); }
}
