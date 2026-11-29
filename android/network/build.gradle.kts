plugins { `java-library`; id("org.jetbrains.kotlin.jvm") }
java { toolchain { languageVersion.set(JavaLanguageVersion.of(21)) } }
tasks.withType<JavaCompile>().configureEach { options.release.set(17) }
kotlin { compilerOptions { jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17) } }
dependencies {
    api(project(":protocol"))
    implementation("io.grpc:grpc-okhttp:1.86.0")
    testImplementation("org.bouncycastle:bcpkix-jdk18on:1.83")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.10.2")
    testImplementation("junit:junit:4.13.2")
    testImplementation("io.grpc:grpc-netty-shaded:1.86.0")
}

// The integration fixture path changes the scope of this test task.
tasks.test {
    val fixture = providers.environmentVariable("JAMKIT_GO_FIXTURE").orNull
    inputs.property("goFixture", fixture.orEmpty())
    if (!fixture.isNullOrBlank()) inputs.file(fixture).withPropertyName("goFixtureBinary")
}
