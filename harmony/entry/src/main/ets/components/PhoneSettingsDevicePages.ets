import { bundleManager, common } from '@kit.AbilityKit';
import { storageStatistics } from '@kit.CoreFileKit';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { ClientModel } from '../models/ClientModel';
import { HubProfile } from '../models/Wire';
import { workoutAccess, WorkoutAccessResult } from '../platform/PhoneWorkoutAccess';
import { screenScrollPreference, ScreenScrollPreference } from '../platform/ScreenScrollPreference';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { screenScrollChoices } from '../core/ScreenWheel';
import { LicenseNotices } from './LicenseNotices';

@ComponentV2
export struct PhoneSettingsDevicePages {
  @Require @Param model:ClientModel;
  @Require @Param page:string;
  @Param elevated:boolean=false;
  @Event onOpen:(page:string)=>void=()=>{};
  @Event onPair:()=>void=()=>{};
  @Local private env:NativeEnvironment=nativeEnvironment;
  @Local version:string='';
  @Local buildNumber:string='';
  @Local cacheBytes:number=-1;
  @Local dataBytes:number=-1;
  @Local storageError:boolean=false;
  @Local licenses:boolean=false;
  @Local renamingHub:string='';
  @Local hubDraft:string='';
  @Local hubSaving:boolean=false;
  @Local screenScroll:ScreenScrollPreference=screenScrollPreference;
  private active:boolean=false;
  private healthRevision:number=0;
  @Local workoutState:string='';
  @Local workoutCode:number=0;
  aboutToAppear():void { this.active=true;this.load().catch(() => {}); }
  aboutToDisappear():void {this.active=false;this.healthRevision++;}
  @Monitor('page') changed():void { this.load().catch(() => {}); }
  private hostContext():common.Context | undefined {
    try { return this.getUIContext().getHostContext(); }
    catch (_) { return undefined; }
  }
  private async load():Promise<void> {
    const healthRevision=++this.healthRevision;
    if (this.page==='phone_health_reports') {
      this.workoutState='';this.workoutCode=0;
      let answer:WorkoutAccessResult=new WorkoutAccessResult('unknown');
      try {
        answer=await workoutAccess(this.hostContext());
      } catch (_) {
        answer=new WorkoutAccessResult('unknown');
      }
      if (this.active && this.page==='phone_health_reports' && healthRevision===this.healthRevision) {
        this.workoutState=answer.state;this.workoutCode=answer.code;
      }
    }
    if (this.page==='phone_live_screen') this.screenScroll.load(this.hostContext());
    if (this.page==='about') {
      try {
        const info=bundleManager.getBundleInfoForSelfSync(bundleManager.BundleFlag.GET_BUNDLE_INFO_DEFAULT);
        this.version=info.versionName;this.buildNumber=String(info.versionCode);
      } catch (_) { this.version='';this.buildNumber=''; }
    }
    if (this.page==='storage') {
      this.storageError=false;
      try {
        const stats=await storageStatistics.getCurrentBundleStats();
        if (this.active && this.page==='storage') { this.cacheBytes=stats.cacheSize;this.dataBytes=stats.dataSize; }
      } catch (_) { if (this.active && this.page==='storage') this.storageError=true; }
    }
  }
  private bytes(value:number):string {
    if (value<0) return '…';
    if (value<1000) return value+' B';
    return value<1000000 ? (value/1000).toFixed(1)+' KB' : value<1000000000 ? (value/1000000).toFixed(1)+' MB' : (value/1000000000).toFixed(1)+' GB';
  }
  @Builder info(label:string,value:string) {
    Row({space:10}) {
      Text(label)
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .fontColor(Colors.ink).layoutWeight(1)
      Text(value)
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontFeature(Tokens.tabularNumerals)
        .fontColor(Colors.secondary)
    }.width('100%').constraintSize({minHeight:48}).padding({left:20,right:20,top:6,bottom:6}).accessibilityGroup(true)
  }
  @Builder action(label:string,id:string,tap:()=>void) {
    Button(label,{type:ButtonType.Normal,buttonStyle:ButtonStyleMode.TEXTUAL})
      .width('100%').constraintSize({minHeight:48})
      .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('buttonPrimary'))
      .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
      .fontColor(Colors.link).onClick(tap).id(id)
  }
  @Builder notices() { LicenseNotices() }
  @Builder hubMenu(profile:HubProfile) {
    Menu() {
      MenuItem({content:tr('rename')}).onClick(()=>{ this.hubDraft=this.model.workspaceName(profile); this.renamingHub=profile.id; }).id('settings.hub.rename')
    }
  }
  private async saveHubName(profile:HubProfile):Promise<void> {
    if (this.hubSaving || this.renamingHub!==profile.id) return;
    this.hubSaving=true;
    try { await this.model.renameWorkspace(profile,this.hubDraft); if (this.renamingHub===profile.id) this.renamingHub=''; }
    catch (_) { if (this.active) this.getUIContext().getPromptAction().showToast({message:tr('cache_unavailable')}); }
    finally { this.hubSaving=false; }
  }
  @Builder hubRename(profile:HubProfile) {
    Column({space:8}) {
      TextInput({text:this.hubDraft,placeholder:profile.name || profile.hubId}).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).onChange((name:string)=>this.hubDraft=name)
        .accessibilityText(tr('workspace_local_name')).onSubmit(()=>this.saveHubName(profile)).enabled(!this.hubSaving).id('settings.hub.rename.input')
      Text(tr('workspace_local_name')).fontSize(Tokens.caption).minFontScale(Tokens.typeMinScaleFor(Tokens.caption)).maxFontScale(Tokens.interfaceScaleFor(Tokens.caption)).fontColor(Colors.secondary)
      Row({space:8}) {
        Button(tr('cancel'),{buttonStyle:ButtonStyleMode.TEXTUAL}).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).fontColor(Colors.link).enabled(!this.hubSaving).onClick(()=>this.renamingHub='')
        Button(tr('save'),{buttonStyle:ButtonStyleMode.TEXTUAL}).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).fontColor(Colors.link).enabled(!this.hubSaving).onClick(()=>this.saveHubName(profile)).id('settings.hub.rename.save')
      }
    }.width('100%').alignItems(HorizontalAlign.Start).padding({left:20,right:20,top:4,bottom:8})
  }
  build() {
    List() {
      ListItem() { Column() {
        if (this.page==='about') {
          this.info(tr('version'),this.version || tr('unknown'))
          this.info(tr('phone_settings_build'),this.buildNumber || tr('unknown'))
          this.action(tr('diagnostics'),'settings.about.diagnostics',()=>this.onOpen('diagnostics'))
          this.action(tr('open_source_licenses'),'settings.about.licenses',()=>{this.licenses=true;})
        } else if (this.page==='phone_health_reports') {
          this.info(tr('phone_auto_workout_reports'),tr('ks_off'))
          Column() {
          if (!this.workoutState) LoadingProgress().height(28).width(28)
          else if (this.workoutState==='granted' || this.workoutState==='not_granted') {
            this.info(tr('phone_workout_access'),tr('phone_workout_'+this.workoutState))
          } else { Text(tr('phone_workout_'+this.workoutState)+(this.workoutCode ? ' ('+this.workoutCode+')':''))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary).width('100%').padding(16) }
          }.width('100%').id('settings.health.access.'+(this.workoutState || 'checking'))
          Text(tr('phone_workout_access_note'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary).padding(16)
          this.action(tr('phone_workout_check'),'settings.health.check',()=>{this.load().catch(() => {});})
        } else if (this.page==='phone_live_screen') {
          Text(tr('phone_screen_scroll_speed'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium).fontColor(Colors.secondary).padding(12)
          ForEach(screenScrollChoices,(choice:string)=>{
            Button({type:ButtonType.Normal}) { Row({space:8}) {
              Text(tr('phone_screen_'+choice))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontColor(Colors.ink).layoutWeight(1)
              if (this.screenScroll.choice===choice) SymbolGlyph($r('sys.symbol.checkmark')).fontSize('17vp').fontColor([Colors.link])
            }.width('100%').padding({left:20,right:20}) }.width('100%').constraintSize({minHeight:48}).backgroundColor(Color.Transparent)
              .accessibilitySelected(this.screenScroll.choice===choice).enabled(this.screenScroll.ready && !this.screenScroll.saving)
              .onClick(()=>{this.screenScroll.choose(choice).then((saved:boolean)=>{if(this.active && !saved)this.getUIContext().getPromptAction().showToast({message:tr('cache_unavailable')});});})
              .id('settings.live_screen.speed.'+choice)
          },(choice:string)=>choice)
          Text(tr('phone_screen_scroll_hint'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary).padding(16)
        } else if (this.page==='storage') {
          this.info(tr('phone_settings_data_size'),this.bytes(this.dataBytes))
          this.info(tr('phone_settings_cache_size'),this.bytes(this.cacheBytes))
          if (this.storageError) this.action(tr('retry'),'settings.storage.retry',()=>{this.load().catch(() => {});})
        } else if (this.page==='phone_hubs') {
          ForEach(this.model.profiles,(profile:HubProfile)=>{
            Button({type:ButtonType.Normal}) {
              this.info(this.model.workspaceName(profile),tr(this.model.workspaceStatus(profile)))
            }.padding(0).width('100%').backgroundColor(Color.Transparent).accessibilitySelected(profile.id===this.model.profile.id)
              .onClick(()=>{ if (profile.id!==this.model.profile.id) this.model.selectProfile(profile).catch((err:Error)=>this.model.reportError(err)); })
              .bindContextMenu(this.hubMenu(profile),ResponseType.LongPress).id('settings.hub.'+profile.id)
            if (this.model.workspaceStatus(profile)==='workspace_pair_again') this.action(tr('workspace_pair_action'),'settings.hub.repair.'+profile.id,()=>this.onPair())
            if (this.renamingHub===profile.id) this.hubRename(profile)
          },(profile:HubProfile)=>profile.id)
          this.action(tr('ssh_settings'),'settings.hub.ssh',()=>this.onOpen('ssh'))
          this.action(tr('diagnostics'),'settings.hub.diagnostics',()=>this.onOpen('diagnostics'))
          this.action(tr('connect'),'settings.hub.add',()=>this.onPair())
        } else if (this.page==='phone_pairing') {
          this.action(tr('connect'),'settings.pairing.connect',()=>this.onPair())
          this.action(tr('phone_machines'),'settings.pairing.machines',()=>this.onOpen('machines'))
          this.action(tr('devices'),'settings.pairing.devices',()=>this.onOpen('devices'))
        }
      }.width('100%').backgroundColor(Colors.card(this.elevated)).borderRadius(PhoneStyle.cardRadius).clip(true) }
    }.width('100%').height('100%').padding({left:16,right:16,top:28,bottom:24}).backgroundColor(Colors.listGroup(this.elevated))
      .bindSheet($$this.licenses,this.notices(),{title:{title:tr('open_source_licenses')},height:SheetSize.LARGE,showClose:true})
  }
}
