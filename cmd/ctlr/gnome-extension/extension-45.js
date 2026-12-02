import Gio from 'gi://Gio';
import {Extension} from 'resource:///org/gnome/shell/extensions/extension.js';
import {getInputSourceManager} from 'resource:///org/gnome/shell/ui/status/keyboard.js';

const api = `<node>
  <interface name="io.github.abakum.ctlr.InputSources">
    <method name="List"><arg type="s" direction="out"/></method>
    <method name="Get"><arg type="s" direction="out"/></method>
    <method name="setLayout"><arg type="u" direction="in"/><arg type="b" direction="out"/></method>
    <method name="ShortcutAvailable"><arg type="s" direction="in"/><arg type="b" direction="out"/></method>
  </interface>
</node>`;

export default class CtlrExtension extends Extension {
    enable() {
        this._object = Gio.DBusExportedObject.wrapJSObject(api, this);
        this._object.export(Gio.DBus.session, '/io/github/abakum/ctlr/InputSources');
    }

    disable() {
        if (this._object)
            this._object.unexport();
        this._object = null;
    }

    List() {
        return Object.values(getInputSourceManager().inputSources)
            .map(source => source.id).join(', ');
    }

    Get() {
        return getInputSourceManager().currentSource?.id ?? '';
    }

    setLayout(index) {
        const source = getInputSourceManager().inputSources[index];
        if (!source)
            return false;
        source.activate(true);
        return true;
    }

    ShortcutAvailable(binding) {
        const action = global.display.grab_accelerator(binding, 0);
        return action !== 0 && global.display.ungrab_accelerator(action);
    }
}
