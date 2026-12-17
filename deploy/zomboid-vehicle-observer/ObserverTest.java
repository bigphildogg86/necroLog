package necrolog.vehicle;

import java.lang.classfile.ClassFile;
import java.lang.classfile.instruction.InvokeInstruction;
import java.util.zip.ZipFile;

public final class ObserverTest {
    public static void main(String[] args) throws Exception {
        try (ZipFile game = new ZipFile(args[0])) {
            byte[] source = game.getInputStream(game.getEntry(Observer.PACKET + ".class")).readAllBytes();
            byte[] changed = Observer.instrument(source);
            if (changed == null) {
                throw new AssertionError("Installed game packet was rejected");
            }
            long count = ClassFile.of().parse(changed).methods().stream()
                .filter(method -> method.methodName().equalsString("process"))
                .flatMap(method -> method.code().orElseThrow().elementStream())
                .filter(element -> element instanceof InvokeInstruction inv
                    && inv.method().owner().name().equalsString("necrolog/vehicle/Observer")
                    && inv.method().name().equalsString("observe"))
                .count();
            if (count != 1) {
                throw new AssertionError("Expected one observer call in the accepted hit handler, found " + count);
            }
            source[0] ^= 1;
            if (Observer.instrument(source) != null) {
                throw new AssertionError("Modified game packet was accepted");
            }
            System.out.println("Observer bytecode hook and version guard passed");
        }
    }
}
