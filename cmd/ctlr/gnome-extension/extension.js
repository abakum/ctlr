const { Gio } = imports.gi;
const Keyboard = imports.ui.status.keyboard;

const api = `<node>
  <interface name="io.github.abakum.ctlr.InputSources">
    <method name="List"><arg type="s" direction="out"/></method>
    <method name="Get"><arg type="s" direction="out"/></method>
    <method name="setLayout"><arg type="u" direction="in"/><arg type="b" direction="out"/></method>
    <method name="ShortcutAvailable"><arg type="s" direction="in"/><arg type="b" direction="out"/></method>
  </interface>
</node>`;

class Extension {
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
        return Object.values(Keyboard.getInputSourceManager().inputSources)
            .map(source => source.id).join(', ');
    }

    Get() {
        return Keyboard.getInputSourceManager().currentSource?.id ?? '';
    }

    setLayout(index) {
        const source = Keyboard.getInputSourceManager().inputSources[index];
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

function init() {
    return new Extension();
}
