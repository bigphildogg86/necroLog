package necrolog.vehicle;

import java.lang.classfile.ClassFile;
import java.lang.classfile.ClassModel;
import java.lang.classfile.ClassTransform;
import java.lang.classfile.Opcode;
import java.lang.classfile.instruction.ReturnInstruction;
import java.lang.constant.ClassDesc;
import java.lang.constant.ConstantDescs;
import java.lang.constant.MethodTypeDesc;
import java.lang.instrument.ClassFileTransformer;
import java.lang.instrument.Instrumentation;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.security.ProtectionDomain;
import java.util.HexFormat;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.regex.Pattern;

public final class Observer {
    static final String PACKET = "zombie/network/packets/hit/VehicleHitZombiePacket";
    private static final String BUILD_42_23_PACKET =
        "6229f053526b46534bf8387768ee7e1e764042f066919bab610d9f924dfbe6ce";
    private static final ClassDesc OBSERVER = ClassDesc.of("necrolog.vehicle.Observer");
    private static final MethodTypeDesc OBSERVE = MethodTypeDesc.of(ConstantDescs.CD_void, ConstantDescs.CD_Object);
    private static final Pattern ACCOUNT = Pattern.compile("[^\\x00-\\x1F\\x7F|]{1,64}");
    private static final AtomicBoolean failed = new AtomicBoolean();
    private static Access access;

    private Observer() {}

    public static void premain(String args, Instrumentation instrumentation) {
        try {
            instrumentation.addTransformer(new ClassFileTransformer() {
                @Override
                public byte[] transform(ClassLoader loader, String name, Class<?> prior,
                                        ProtectionDomain domain, byte[] bytes) {
                    if (!PACKET.equals(name) || prior != null) {
                        return null;
                    }
                    try {
                        byte[] updated = instrument(bytes);
                        if (updated == null) {
                            System.err.println("[necroLog] vehicle observer skipped an unknown packet build");
                        } else {
                            System.out.println("[necroLog] vehicle observer installed after server packet processing");
                        }
                        return updated;
                    } catch (RuntimeException | LinkageError failure) {
                        System.err.println("[necroLog] vehicle observer disabled: " + failure.getClass().getSimpleName());
                        return null;
                    }
                }
            });
        } catch (RuntimeException | LinkageError failure) {
            System.err.println("[necroLog] vehicle observer could not register: " + failure.getClass().getSimpleName());
        }
    }

    static byte[] instrument(byte[] bytes) {
        final String fingerprint;
        try {
            fingerprint = HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(bytes));
        } catch (NoSuchAlgorithmException impossible) {
            throw new IllegalStateException(impossible);
        }
        if (!BUILD_42_23_PACKET.equals(fingerprint)) {
            return null;
        }
        ClassFile classFile = ClassFile.of();
        ClassModel model = classFile.parse(bytes);
        return classFile.transformClass(model, ClassTransform.transformingMethodBodies(
            method -> method.methodName().equalsString("process") && method.methodType().equalsString("()V"),
            (code, element) -> {
                if (element instanceof ReturnInstruction ret && ret.opcode() == Opcode.RETURN) {
                    code.aload(0).invokestatic(OBSERVER, "observe", OBSERVE);
                }
                code.with(element);
            }));
    }

    // Runs only after the validated packet has finished the engine's hit logic.
    // The observer neither changes game objects nor sends network commands.
    public static void observe(Object packet) {
        if (failed.get()) {
            return;
        }
        try {
            if (access == null) {
                access = new Access(packet.getClass());
            }
            Object player = access.player.invoke(packet);
            Object zombie = access.character.invoke(access.target.get(packet));
            Object car = access.vehicle.invoke(access.vehicleId.get(packet));
            if (player == null || zombie == null || car == null || access.driver.invoke(car) != player) {
                return;
            }
            String account = (String) access.username.invoke(player);
            if (account == null || !ACCOUNT.matcher(account).matches()
                || account.getBytes(StandardCharsets.UTF_8).length > 64) {
                return;
            }
            int zombieId = ((Number) access.zombieId.invoke(zombie)).intValue();
            int carId = ((Number) access.carId.invoke(car)).intValue();
            access.log.invoke(null, "necrolog", "v1|vehicle_zombie_hit|" + account + "|" + zombieId + "|" + carId);
        } catch (ReflectiveOperationException | RuntimeException | LinkageError failure) {
            if (failed.compareAndSet(false, true)) {
                System.err.println("[necroLog] vehicle observer disabled: " + failure.getClass().getSimpleName());
            }
        }
    }

    private static final class Access {
        final Method player, character, vehicle, driver, username, zombieId, carId, log;
        final Field target, vehicleId;

        Access(Class<?> packet) throws ReflectiveOperationException {
            ClassLoader loader = packet.getClassLoader();
            player = packet.getMethod("getPlayer");
            target = packet.getDeclaredField("target");
            vehicleId = packet.getSuperclass().getDeclaredField("vehicleId");
            if (!target.trySetAccessible() || !vehicleId.trySetAccessible()) {
                throw new IllegalAccessException("vehicle packet fields");
            }
            character = target.getType().getMethod("getCharacter");
            vehicle = vehicleId.getType().getMethod("getVehicle");
            driver = vehicle.getReturnType().getMethod("getDriver");
            username = player.getReturnType().getMethod("getUsername");
            zombieId = Class.forName("zombie.characters.IsoZombie", false, loader).getMethod("getOnlineID");
            carId = vehicle.getReturnType().getMethod("getId");
            log = Class.forName("zombie.Lua.LuaManager$GlobalObject", false, loader)
                .getMethod("writeLog", String.class, String.class);
        }
    }
}
