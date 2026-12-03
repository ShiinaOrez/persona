import { Tokens, PersonaTypeRole } from './Tokens';
import { Colors } from './Colors';
import { nativeEnvironment } from '../platform/NativeEnvironment';

type PersonaButtonRole = 'primary' | 'secondary' | 'quiet' | 'chrome' | 'icon' | 'iconPrimary';

/** An ArkUI attribute modifier keeps native Button behavior and one set of style roles across modules. */
class PersonaButtonModifier implements AttributeModifier<ButtonAttribute> {
  private readonly role: PersonaButtonRole;
  private readonly compact: boolean;
  constructor(role: PersonaButtonRole, compact: boolean = false) {
    this.role = role;
    this.compact = compact;
  }
  applyNormalAttribute(button: ButtonAttribute): void {
    if (this.role === 'icon' || this.role === 'iconPrimary') {
      const primary = this.role === 'iconPrimary';
      button.buttonStyle(primary ? ButtonStyleMode.EMPHASIZED : ButtonStyleMode.TEXTUAL)
        .backgroundColor(primary ? Colors.action : Color.Transparent).fontColor(primary ? Colors.onAction : Colors.link)
        .width(Tokens.touch).height(Tokens.touch).constraintSize({ minWidth: Tokens.touch, minHeight: Tokens.touch, maxWidth: Tokens.touch, maxHeight: Tokens.touch })
        .padding(0).borderRadius(Tokens.capsule);
      return;
    }
    if (this.role === 'chrome') {
      button.buttonStyle(ButtonStyleMode.TEXTUAL).backgroundColor(Color.Transparent).fontColor(Colors.ink)
        .width(Tokens.chrome).height(Tokens.chrome).padding(0).borderRadius(Tokens.card)
        .responseRegion({ x: -Tokens.fine, y: -Tokens.fine, width: Tokens.touch, height: Tokens.touch });
      return;
    }
    const typeRole: PersonaTypeRole = this.role === 'primary' ? 'buttonPrimary' : 'buttonSecondary';
    button.constraintSize({ minHeight: Tokens.touch })
      .fontSize(Tokens.typeSize(typeRole, this.compact))
      .minFontScale(Tokens.typeMinScale(typeRole))
      .maxFontScale(Tokens.typeMaxScale(typeRole))
      .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap });
    if (this.role === 'primary') button.buttonStyle(ButtonStyleMode.EMPHASIZED).backgroundColor(Colors.action)
      .fontColor(Colors.onAction).fontWeight(FontWeight.Medium).borderRadius(Tokens.capsule)
      .shadow({ radius: 10, color: Colors.buttonPrimaryShadow, offsetY: 3 });
    else if (this.role === 'secondary') button.buttonStyle(ButtonStyleMode.NORMAL).backgroundColor(Colors.control)
      .fontColor(Colors.link).fontWeight(FontWeight.Medium).borderRadius(Tokens.capsule)
      .border({ width: 0.5, color: Colors.divider, radius: Tokens.capsule });
    else button.buttonStyle(ButtonStyleMode.TEXTUAL).backgroundColor(Color.Transparent).fontColor(Colors.link)
      .padding({ left: Tokens.inset, right: Tokens.inset, top: Tokens.gap, bottom: Tokens.gap });
  }
}

export class ButtonStyles {
  static touchRegion(side: number): Rectangle {
    const hit = Math.max(44, side), offset = (side - hit) / 2;
    return { x: offset, y: offset, width: hit, height: hit };
  }
  static barTouchRegion(height: number): Rectangle {
    const hit = Math.max(44, height), yOffset = (height - hit) / 2;
    return { x: 0, y: yOffset, width: '100%', height: hit };
  }
  static readonly icon: AttributeModifier<ButtonAttribute> = new PersonaButtonModifier('icon', false);
  static readonly iconPrimary: AttributeModifier<ButtonAttribute> = new PersonaButtonModifier('iconPrimary', false);
  static readonly chrome: AttributeModifier<ButtonAttribute> = new PersonaButtonModifier('chrome', false);
  private static readonly primaryRegular: AttributeModifier<ButtonAttribute> = new PersonaButtonModifier('primary', false);
  private static readonly primaryCompact: AttributeModifier<ButtonAttribute> = new PersonaButtonModifier('primary', true);
  private static readonly secondaryRegular: AttributeModifier<ButtonAttribute> = new PersonaButtonModifier('secondary', false);
  private static readonly secondaryCompact: AttributeModifier<ButtonAttribute> = new PersonaButtonModifier('secondary', true);
  private static readonly quietRegular: AttributeModifier<ButtonAttribute> = new PersonaButtonModifier('quiet', false);
  private static readonly quietCompact: AttributeModifier<ButtonAttribute> = new PersonaButtonModifier('quiet', true);
  static primaryFor(compact: boolean): AttributeModifier<ButtonAttribute> {
    return compact ? ButtonStyles.primaryCompact : ButtonStyles.primaryRegular;
  }
  static secondaryFor(compact: boolean): AttributeModifier<ButtonAttribute> {
    return compact ? ButtonStyles.secondaryCompact : ButtonStyles.secondaryRegular;
  }
  static quietFor(compact: boolean): AttributeModifier<ButtonAttribute> {
    return compact ? ButtonStyles.quietCompact : ButtonStyles.quietRegular;
  }
  static get primary(): AttributeModifier<ButtonAttribute> {
    return ButtonStyles.primaryFor(nativeEnvironment.isCompactSlab);
  }
  static get secondary(): AttributeModifier<ButtonAttribute> {
    return ButtonStyles.secondaryFor(nativeEnvironment.isCompactSlab);
  }
  static get quiet(): AttributeModifier<ButtonAttribute> {
    return ButtonStyles.quietFor(nativeEnvironment.isCompactSlab);
  }
}

/** Native Select remains the picker; compact text treatment avoids another filled action slab. */
class PersonaSelectModifier implements AttributeModifier<SelectAttribute> {
  private readonly fontSizeVp: string;
  constructor(fontSizeVp: string) { this.fontSizeVp = fontSizeVp; }
  applyNormalAttribute(select: SelectAttribute): void {
    select.controlSize(ControlSize.SMALL)
      .constraintSize({ minHeight: Tokens.controlCompact })
      .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
      .font({ size: this.fontSizeVp, weight: FontWeight.Normal })
      .optionFont({ size: this.fontSizeVp, weight: FontWeight.Normal })
      .selectedOptionFont({ size: this.fontSizeVp, weight: FontWeight.Medium })
      .fontColor(Colors.secondary)
      .backgroundColor(Color.Transparent);
  }
}
export class SelectStyles {
  private static readonly cache: Map<string, AttributeModifier<SelectAttribute>> = new Map();
  static inlineFor(fontScale: number, compact: boolean): AttributeModifier<SelectAttribute> {
    const size = Tokens.cappedFontVp('bodyUi', fontScale, compact);
    let mod = SelectStyles.cache.get(size);
    if (!mod) {
      mod = new PersonaSelectModifier(size);
      SelectStyles.cache.set(size, mod);
    }
    return mod;
  }
  static get inline(): AttributeModifier<SelectAttribute> {
    return SelectStyles.inlineFor(nativeEnvironment.fontScale, nativeEnvironment.isCompactSlab);
  }
}

/** Keep the first row in place when a sheet gains a field, an error, or a result. */
class FormScrollModifier implements AttributeModifier<ScrollAttribute> {
  applyNormalAttribute(scroll: ScrollAttribute): void {
    scroll.align(Alignment.Top).scrollBar(BarState.Auto);
  }
}

export class ScrollStyles {
  static readonly form: AttributeModifier<ScrollAttribute> = new FormScrollModifier();
}
